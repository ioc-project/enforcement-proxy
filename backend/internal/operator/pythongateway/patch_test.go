// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package pythongateway

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
)

func fixture() Request {
	d := appsv1.Deployment{}
	d.Name = "radar"
	d.Namespace = "sample"
	d.UID = "original"
	d.ResourceVersion = "7"
	d.Spec.Template.Spec.Containers = []v1.Container{
		{Name: "app", Image: "app:1", Env: []v1.EnvVar{{Name: "KEEP", Value: "yes"}}},
		{Name: "metrics", Image: "metrics:1"},
	}
	return Request{Deployment: d, Reference: "kubernetes:sample/Deployment:radar", Container: "app", UID: "original",
		RunAs: 1001, Owner: "0123456789abcdef0123456789abcdef", Image: "test:1", SidecarImage: "sidecar:1", WasmImage: "wasm:1", Pull: "Never",
		Input:       json.RawMessage(`{"MAS":"mas","Port":18444,"Agents":{"one":"a","two":"b"}}`),
		Environment: map[string]string{"CF_ENFORCEMENT_ADDRESS": "test:9003", "ENFORCEMENT_FAILURE_POSTURE": "fail_closed"}}
}

func apply(t *testing.T, r Request) Request {
	t.Helper()
	request, _ := json.Marshal(r)
	var patch bytes.Buffer
	if err := Render(bytes.NewReader(request), &patch); err != nil {
		t.Fatal(err)
	}
	original, _ := json.Marshal(r.Deployment)
	merged, err := strategicpatch.StrategicMergePatch(original, patch.Bytes(), &appsv1.Deployment{})
	if err != nil {
		t.Fatal(err)
	}
	r.Deployment = appsv1.Deployment{}
	if err = json.Unmarshal(merged, &r.Deployment); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSharedDeployment(t *testing.T) {
	r := apply(t, fixture())
	spec := &r.Deployment.Spec.Template.Spec
	if len(spec.InitContainers) != 3 || spec.InitContainers[0].Image != "sidecar:1" || spec.InitContainers[1].Image != "wasm:1" ||
		!slices.Equal(spec.InitContainers[2].Command, []string{"/etc/sidecar/plugins/ioc-proxy-entrypoint", "cooperative"}) || *spec.InitContainers[2].RestartPolicy != v1.ContainerRestartPolicyAlways || spec.InitContainers[2].StartupProbe == nil ||
		len(spec.Volumes) != 3 || !spec.Containers[0].VolumeMounts[0].ReadOnly || len(spec.Containers[1].VolumeMounts) != 0 {
		t.Fatal("incorrect projection")
	}
	if !slices.Contains(spec.InitContainers[0].Command, "/ioc-proxy-entrypoint") || !slices.Equal(spec.InitContainers[2].StartupProbe.Exec.Command, []string{supervisor, "cooperative", "--ready"}) {
		t.Fatal("missing shared installer or readiness command")
	}
	if patch, err := r.patch(); err != nil || len(patch) != 0 {
		t.Fatalf("repeat: %v %v", patch, err)
	}
	spec.Containers[0].Image = "app:2"
	r.Remove = true
	restored := apply(t, r)
	want := fixture()
	want.Deployment.Spec.Template.Spec.Containers[0].Image = "app:2"
	gotJSON, _ := json.Marshal(restored.Deployment)
	wantJSON, _ := json.Marshal(want.Deployment)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("restoration changed app: %s", gotJSON)
	}
	if patch, err := restored.patch(); err != nil || len(patch) != 0 {
		t.Fatal("repeat removal")
	}
}

func TestRefusesConflicts(t *testing.T) {
	for _, change := range []func(*Request){
		func(r *Request) { r.UID = "replaced" },
		func(r *Request) {
			*r = apply(t, *r)
			r.Remove = true
			s := &r.Deployment.Spec.Template.Spec
			s.InitContainers = nil
			s.Containers[0].Env = append(s.Containers[0].Env, v1.EnvVar{Name: variable, Value: mount + "/clients.json"})
		},
		func(r *Request) { r.Reference = "kubernetes:other/Deployment:radar" },
		func(r *Request) { r.Container = "absent" },
		func(r *Request) {
			r.Input = json.RawMessage(`{"MAS":"mas","Port":18444,"Agents":{"one":"a","two":"a"}}`)
		},
		func(r *Request) { r.Deployment.Spec.Template.Spec.Containers[0].Env[0].Name = variable },
		func(r *Request) { r.Deployment.Spec.Template.Spec.HostNetwork = true },
		func(r *Request) {
			*r = apply(t, *r)
			r.Remove = true
			r.Deployment.Spec.Template.Spec.InitContainers[0].Image = "changed"
		},
		func(r *Request) { *r = apply(t, *r); r.Remove = true; r.Owner = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" },
	} {
		r := fixture()
		change(&r)
		if _, err := r.patch(); err == nil {
			t.Error("unsafe patch accepted")
		}
	}
}

func TestRefusesCooperativeInputOverride(t *testing.T) {
	r := fixture()
	r.Environment["IOC_COOPERATIVE_INPUT"] = "{}"
	if _, err := r.patch(); err == nil {
		t.Fatal("environment can replace operator-provided identities")
	}
}
