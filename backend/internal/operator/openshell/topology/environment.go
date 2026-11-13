// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"context"
	"errors"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
)

// Kubernetes expansion is single-pass: envFrom values remain literal, explicit
// env values see previously defined values, and $$ escapes a single dollar.
func openShellExpand(value string, env map[string]string) string {
	var out strings.Builder
	for i := 0; i < len(value); {
		if value[i] != '$' || i+1 == len(value) {
			out.WriteByte(value[i])
			i++
			continue
		}
		if value[i+1] == '$' {
			out.WriteByte('$')
			i += 2
			continue
		}
		if value[i+1] == '(' {
			if end := strings.IndexByte(value[i+2:], ')'); end >= 0 {
				end += i + 2
				key := value[i+2 : end]
				if v, ok := env[key]; ok {
					out.WriteString(v)
				} else {
					out.WriteString(value[i : end+1])
				}
				i = end + 1
				continue
			}
		}
		out.WriteByte(value[i])
		i++
	}
	return out.String()
}

func (r *Builder) openShellEnvironment(ctx context.Context, dep *appsv1.Deployment, dependencies map[string]openShellDependency) (map[string]string, error) {
	env := map[string]string{}
	read := func(kind, name string, optional bool) (map[string]string, error) {
		values := map[string]string{}
		var obj client.Object
		if kind == "Secret" {
			obj = &corev1.Secret{}
		} else {
			obj = &corev1.ConfigMap{}
		}
		err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: name}, obj)
		if apierrors.IsNotFound(err) && optional {
			dependencies[kind+"/"+name] = openShellDependency{Kind: kind, Name: name}
			return values, nil
		}
		if err != nil {
			return nil, errors.New("OpenShell environment dependency unavailable")
		}
		dependencies[kind+"/"+name] = openShellDependency{Kind: kind, Name: name, UID: string(obj.GetUID()), Version: obj.GetResourceVersion()}
		switch v := obj.(type) {
		case *corev1.Secret:
			for k, v := range v.Data {
				values[k] = string(v)
			}
		case *corev1.ConfigMap:
			for k, v := range v.Data {
				values[k] = v
			}
		}
		return values, nil
	}
	optional := func(v *bool) bool { return v != nil && *v }
	for _, from := range dep.Spec.Template.Spec.Containers[0].EnvFrom {
		kind, name, opt := "", "", false
		if from.ConfigMapRef != nil && from.SecretRef == nil {
			kind, name, opt = "ConfigMap", from.ConfigMapRef.Name, optional(from.ConfigMapRef.Optional)
		} else if from.SecretRef != nil && from.ConfigMapRef == nil {
			kind, name, opt = "Secret", from.SecretRef.Name, optional(from.SecretRef.Optional)
		} else {
			return nil, errors.New("OpenShell envFrom requires one dependency")
		}
		values, err := read(kind, name, opt)
		if err != nil {
			return nil, err
		}
		for k, v := range values {
			env[from.Prefix+k] = v
		}
	}
	for _, entry := range dep.Spec.Template.Spec.Containers[0].Env {
		value := entry.Value
		if entry.ValueFrom != nil {
			if value != "" {
				return nil, errors.New("OpenShell environment has conflicting sources")
			}
			kind, name, key, opt := "", "", "", false
			ref := entry.ValueFrom
			if ref.ConfigMapKeyRef != nil && ref.SecretKeyRef == nil && ref.FieldRef == nil && ref.ResourceFieldRef == nil {
				v := ref.ConfigMapKeyRef
				kind, name, key, opt = "ConfigMap", v.Name, v.Key, optional(v.Optional)
			} else if ref.SecretKeyRef != nil && ref.ConfigMapKeyRef == nil && ref.FieldRef == nil && ref.ResourceFieldRef == nil {
				v := ref.SecretKeyRef
				kind, name, key, opt = "Secret", v.Name, v.Key, optional(v.Optional)
			} else {
				return nil, errors.New("OpenShell downward or resource environment is unsupported")
			}
			values, err := read(kind, name, opt)
			if err != nil {
				return nil, err
			}
			var ok bool
			value, ok = values[key]
			if !ok {
				if opt {
					continue
				}
				return nil, errors.New("OpenShell environment dependency key unavailable")
			}
		} else {
			value = openShellExpand(value, env)
		}
		env[entry.Name] = value
	}
	if err := validateOpenShellKubeEnvironment(env); err != nil {
		return nil, err
	}
	return env, nil
}

func validateOpenShellKubeEnvironment(env map[string]string) error {
	for key, value := range env {
		if !native.Environment.MatchString(key) || strings.HasPrefix(key, "OPENSHELL_") || len(value) > 8192 || strings.ContainsAny(value, "\x00\r\n") {
			return errors.New("OpenShell environment is unsupported by native provisioning")
		}
	}
	return nil
}
