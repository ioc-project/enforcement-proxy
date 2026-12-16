// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package pythongateway renders scoped, optimistic Deployment changes. It has
// no cluster credentials and does not participate in Istio binding admission.
package pythongateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
)

const (
	sidecar  = "ioc-python-gateway"
	mount    = "/run/ioc-python"
	variable = "IOC_PYTHON_CLIENTS"
)

type Request struct {
	Deployment                                    appsv1.Deployment
	Reference, Container, Owner, UID, Image, Pull string
	RunAs                                         int64
	Environment                                   map[string]string
	Input                                         json.RawMessage
	Remove                                        bool
}
type object = map[string]any

func Render(r io.Reader, w io.Writer) error {
	var req Request
	if err := json.NewDecoder(r).Decode(&req); err != nil {
		return errors.New("invalid Python workload request")
	}
	patch, err := req.patch()
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(patch)
}

func (r Request) gateway() (v1.Container, error) {
	var in struct {
		MAS, GatewayHost string
		Agents           map[string]string
		Port             int
		Providers        []declaration.ExternalIdentity
	}
	if json.Unmarshal(r.Input, &in) != nil || in.GatewayHost != "" || in.Port < 1024 || in.Port > 65535 || len(in.Agents) == 0 ||
		r.RunAs <= 0 || r.Image == "" || (r.Pull != "Never" && r.Pull != "Always") ||
		!regexp.MustCompile("^[a-f0-9]{32}$").MatchString(r.Owner) {
		return v1.Container{}, errors.New("invalid cooperative gateway input")
	}
	ids := declaration.IdentityConfig{MASID: in.MAS, ExternalDestinations: in.Providers}
	ids.Workloads = []declaration.WorkloadIdentity{{Reference: r.Reference, Kind: declaration.AgentResource, AgentIDs: in.Agents}}
	if err := ids.ValidatePythonDeployment(); err != nil {
		return v1.Container{}, err
	}
	if r.Environment["ENFORCEMENT_FAILURE_POSTURE"] != "fail_closed" || r.Environment["CF_ENFORCEMENT_ADDRESS"] == "" {
		return v1.Container{}, errors.New("missing enforcement configuration")
	}
	env := []v1.EnvVar{{Name: "IOC_PYTHON_OWNER", Value: r.Owner}, {Name: "IOC_PYTHON_INPUT", Value: string(r.Input)}}
	for k, v := range r.Environment {
		if strings.HasPrefix(k, "IOC_PYTHON_") {
			return v1.Container{}, errors.New("reserved environment")
		}
		env = append(env, v1.EnvVar{Name: k, Value: v})
	}
	sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
	always := v1.ContainerRestartPolicyAlways
	yes, no := true, false
	probe := &v1.Probe{ProbeHandler: v1.ProbeHandler{Exec: &v1.ExecAction{Command: []string{"/usr/local/bin/ioc-python-gateway", "--ready"}}}, PeriodSeconds: 3, TimeoutSeconds: 2, FailureThreshold: 10, SuccessThreshold: 1}
	return v1.Container{Name: sidecar, Image: r.Image, ImagePullPolicy: v1.PullPolicy(r.Pull), RestartPolicy: &always,
		StartupProbe: probe, ReadinessProbe: probe, Env: env, TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: v1.TerminationMessageReadFile,
		SecurityContext: &v1.SecurityContext{RunAsUser: &r.RunAs, RunAsNonRoot: &yes, AllowPrivilegeEscalation: &no, Capabilities: &v1.Capabilities{Drop: []v1.Capability{"ALL"}}, SeccompProfile: &v1.SeccompProfile{Type: v1.SeccompProfileTypeRuntimeDefault}},
		VolumeMounts:    []v1.VolumeMount{{Name: sidecar, MountPath: "/exchange"}}}, nil
}

func (r Request) patch() (object, error) {
	d := r.Deployment
	if r.Reference != fmt.Sprintf("kubernetes:%s/Deployment:%s", d.Namespace, d.Name) || r.UID == "" || string(d.UID) != r.UID ||
		d.ResourceVersion == "" || d.DeletionTimestamp != nil || d.Spec.Template.Spec.HostNetwork || d.Spec.Paused {
		return nil, errors.New("wrong or unsupported Deployment owner")
	}
	gw, err := r.gateway()
	if err != nil {
		return nil, err
	}
	vol := v1.Volume{Name: sidecar, VolumeSource: v1.VolumeSource{EmptyDir: &v1.EmptyDirVolumeSource{Medium: v1.StorageMediumMemory}}}
	vm := v1.VolumeMount{Name: sidecar, MountPath: mount, ReadOnly: true}
	ev := v1.EnvVar{Name: variable, Value: mount + "/clients.json"}
	s := d.Spec.Template.Spec
	found := false
	var volumeFound, sidecarFound, mountFound, envFound bool
	drift := errors.New("reserved Python gateway resources conflict or drifted")
	for _, v := range s.Volumes {
		if v.Name == sidecar {
			if volumeFound || !reflect.DeepEqual(v, vol) {
				return nil, drift
			}
			volumeFound = true
		}
	}
	for _, c := range s.InitContainers {
		if c.Name == sidecar {
			if sidecarFound || !reflect.DeepEqual(c, gw) {
				return nil, drift
			}
			sidecarFound = true
			continue
		}
		for _, m := range c.VolumeMounts {
			if m.Name == sidecar {
				return nil, drift
			}
		}
	}
	for _, c := range s.Containers {
		if c.Name == sidecar {
			return nil, drift
		}
		app := c.Name == r.Container
		if app {
			found = true
			security := s.SecurityContext
			var uid *int64
			if security != nil {
				uid = security.RunAsUser
			}
			if c.SecurityContext != nil && c.SecurityContext.RunAsUser != nil {
				uid = c.SecurityContext.RunAsUser
			}
			if uid != nil && *uid != r.RunAs {
				return nil, errors.New("application UID mismatch")
			}
		}
		for _, m := range c.VolumeMounts {
			if m.Name == sidecar || (app && m.MountPath == mount) {
				if mountFound || !app || !reflect.DeepEqual(m, vm) {
					return nil, drift
				}
				mountFound = true
			}
		}
		if app {
			for _, v := range c.Env {
				if v.Name == variable {
					if envFound || v != ev {
						return nil, drift
					}
					envFound = true
				}
			}
		}
	}
	if !found || sidecarFound != volumeFound || sidecarFound != mountFound || sidecarFound != envFound {
		return nil, drift
	}
	if sidecarFound != r.Remove {
		return object{}, nil
	}
	var gateway, volume, client, env any = gw, vol, vm, ev
	if r.Remove {
		gateway = object{"name": sidecar, "$patch": "delete"}
		volume = gateway
		client = object{"mountPath": mount, "$patch": "delete"}
		env = object{"name": variable, "$patch": "delete"}
	}
	app := object{"name": r.Container, "env": []any{env}, "volumeMounts": []any{client}}
	spec := object{"initContainers": []any{gateway}, "volumes": []any{volume}, "containers": []any{app}}
	return object{"metadata": object{"uid": d.UID, "resourceVersion": d.ResourceVersion}, "spec": object{"template": object{"spec": spec}}}, nil
}
