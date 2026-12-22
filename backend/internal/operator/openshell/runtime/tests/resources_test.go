// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	openruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/runtime"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestOpenShellKubeTrustRecoveryAndLoss(t *testing.T) {
	r, c, _, _ := fixture(t)
	b := kube.Object(kube.BindingGVK, "team", "native-binding")
	b.SetUID("binding-uid")
	if err := c.Create(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	first, err := r.Material(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Material(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Trust.Data["signing.pem"], second.Trust.Data["signing.pem"]) {
		t.Fatal("signer changed on recovery")
	}
	if err = c.Delete(context.Background(), first.Trust); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Material(context.Background(), b); err == nil {
		t.Fatal("lost signing trust silently recreated")
	}
}

func TestOpenShellKubeTrustRejectsTampering(t *testing.T) {
	r, c, _, _ := fixture(t)
	b := kube.Object(kube.BindingGVK, "team", "native-binding")
	b.SetUID("binding-uid")
	if err := c.Create(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	material, err := r.Material(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	// A replaced key must fail even if a privileged writer copies provenance.
	bad := material.Trust.DeepCopy()
	if err = c.Delete(context.Background(), bad); err != nil {
		t.Fatal(err)
	}
	bad.ResourceVersion = ""
	bad.Data["client.key"] = bad.Data["middleware.key"]
	raw, _ := json.Marshal(bad.Data)
	bad.Annotations[nativeopenshell.TrustHashAnnotation] = common.Hash(raw)
	if err = c.Create(context.Background(), bad); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Material(context.Background(), b); err == nil {
		t.Fatal("mismatched TLS key accepted")
	}
}

func openShellResourceRuntime() map[string]string {
	runtime := map[string]string{"OPENSHELL_CNI_QUALIFIED": "true", "OPENSHELL_GATEWAY_SERVICE_ACCOUNT": "fixed-gateway", "OPENSHELL_SANDBOX_SERVICE_ACCOUNT": "fixed-sandbox", "CF_ENFORCEMENT_ADDRESS": "cf:443", "CF_ENFORCEMENT_TIMEOUT": "2s"}
	for _, key := range []string{"OPENSHELL_GATEWAY_IMAGE", "OPENSHELL_SANDBOX_IMAGE", "OPENSHELL_SUPERVISOR_IMAGE", "OPENSHELL_CLIENT_IMAGE", "OPENSHELL_MIDDLEWARE_IMAGE"} {
		runtime[key] = "registry/image@sha256:" + strings.Repeat("a", 64)
	}
	return runtime
}

func TestOpenShellKubeTimeouts(t *testing.T) {
	for _, tt := range []struct{ name, cf, middleware, gateway string }{
		{"defaults", "2s", "3s", "4s"},
		{"custom", "5s", "6500ms", "8000ms"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, _, _ := fixture(t)
			_ = rbacv1.AddToScheme(c.Scheme())
			r.Config.Installation = "installation"
			ctx := context.Background()
			b := kube.Object(kube.BindingGVK, "team", "native-binding")
			b.SetUID("binding-uid")
			if err := c.Create(ctx, b); err != nil {
				t.Fatal(err)
			}
			material, err := r.Material(ctx, b)
			if err != nil {
				t.Fatal(err)
			}
			input := openShellResourceRuntime()
			if tt.name == "custom" {
				input["CF_ENFORCEMENT_TIMEOUT"] = tt.cf
				input["OPENSHELL_MIDDLEWARE_TIMEOUT"] = tt.middleware
				input["OPENSHELL_GATEWAY_TIMEOUT"] = tt.gateway
			}
			plan := topology.Plan{Generation: strings.Repeat("a", 64)}
			if err := r.EnsureResources(ctx, b, plan, material, input, openshellmiddleware.Config{}, nil); err != nil {
				t.Fatal(err)
			}
			dep := &appsv1.Deployment{}
			if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "native-binding-middleware"}, dep); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{}
			for _, entry := range dep.Spec.Template.Spec.Containers[0].Env {
				env[entry.Name] = entry.Value
			}
			if env["CF_ENFORCEMENT_TIMEOUT"] != tt.cf || env["OPENSHELL_MIDDLEWARE_TIMEOUT"] != tt.middleware || env["OPENSHELL_GATEWAY_TIMEOUT"] != "" {
				t.Fatal("incorrect middleware timeout configuration")
			}
			configs := &corev1.ConfigMapList{}
			if err := c.List(ctx, configs, client.InNamespace("team")); err != nil {
				t.Fatal(err)
			}
			var gateway string
			for _, cm := range configs.Items {
				gateway += cm.Data["gateway.toml"]
			}
			if !strings.Contains(gateway, `timeout = "`+tt.gateway+`"`) {
				t.Fatalf("expected gateway timeout %s", tt.gateway)
			}
		})
	}
}

func TestOpenShellKubeRejectsInvalidTimeouts(t *testing.T) {
	for _, tt := range []struct{ cf, middleware, gateway string }{
		{"0s", "3s", "4s"}, {"3s", "3000ms", "4s"}, {"2s", "5s", "4s"},
		{"2s", "3s", "3s"}, {"2s", "3s", "4.5s"}, {"2s", "3s", "30001ms"},
		{"1ms", "2ms", "9ms"}, {"2s", "bad", "4s"},
	} {
		input := openShellResourceRuntime()
		input["CF_ENFORCEMENT_TIMEOUT"] = tt.cf
		input["OPENSHELL_MIDDLEWARE_TIMEOUT"] = tt.middleware
		input["OPENSHELL_GATEWAY_TIMEOUT"] = tt.gateway
		if _, err := nativeopenshell.GatewayConfig(nativeopenshell.Material{}, input); err == nil {
			t.Errorf("accepted invalid timeouts: %+v", tt)
		}
	}
}

func TestOpenShellKubeResourcesSeparateCredentialsAndActivation(t *testing.T) {
	r, c, _, _ := fixture(t)
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	ctx := context.Background()
	b := kube.Object(kube.BindingGVK, "team", "native-binding")
	b.SetUID("binding-uid")
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	material, err := r.Material(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	plan := topology.Plan{Generation: strings.Repeat("a", 64)}
	runtime := openShellResourceRuntime()
	if err = r.EnsureResources(ctx, b, plan, material, runtime, openshellmiddleware.Config{}, nil); err != nil {
		t.Fatal(err)
	}
	clientDep := &appsv1.Deployment{}
	if err = c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "native-binding-client"}, clientDep); err != nil {
		t.Fatal(err)
	}
	original := clientDep.Spec.Template.DeepCopy()
	for _, role := range []string{"gateway", "client", "middleware"} {
		dep := &appsv1.Deployment{}
		if err = c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "native-binding-" + role}, dep); err != nil {
			t.Fatal(err)
		}
		if dep.Spec.Template.Annotations[nativeopenshell.BindingUIDAnnotation] != "binding-uid" {
			t.Fatal("missing physical binding provenance")
		}
		if role == "gateway" {
			var configMount corev1.VolumeMount
			for _, mount := range dep.Spec.Template.Spec.Containers[0].VolumeMounts {
				if mount.Name == "config" {
					configMount = mount
				}
			}
			// The pinned gateway refuses symlinks, including ConfigMap directory keys.
			if configMount.MountPath != "/run/ioc/gateway.toml" || configMount.SubPath != "gateway.toml" || !configMount.ReadOnly {
				t.Fatalf("gateway requires a regular-file config mount: %+v", configMount)
			}
		}
		for _, volume := range dep.Spec.Template.Spec.Volumes {
			if volume.Secret != nil && volume.Secret.SecretName == material.Trust.Name {
				for _, item := range volume.Secret.Items {
					if (item.Key == "signing.pem" && role != "gateway") || (item.Key == "client.key" && role != "client") || (item.Key == "middleware.key" && role != "middleware") {
						t.Fatalf("%s received %s", role, item.Key)
					}
				}
			}
		}
	}
	ca := &corev1.Secret{}
	if err = c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "native-binding-supervisor-ca"}, ca); err != nil {
		t.Fatal(err)
	}
	if len(ca.Data) != 1 || !bytes.Equal(ca.Data["ca.crt"], material.Trust.Data["ca.crt"]) {
		t.Fatal("supervisor received private trust")
	}
	configmaps := &corev1.ConfigMapList{}
	if err = c.List(ctx, configmaps, client.InNamespace("team")); err != nil {
		t.Fatal(err)
	}
	for _, cm := range configmaps.Items {
		if raw := cm.Data["middleware.json"]; raw != "" {
			var cfg openshellmiddleware.Config
			if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
				t.Fatal(err)
			}
			gate := cfg.Activation.Kubernetes
			if gate.BindingUID != "binding-uid" || gate.Generation != plan.Generation || gate.Epoch != "installation:binding-uid" || gate.PodUIDPath == "" || gate.TokenPath == "" || gate.CAPath == "" {
				t.Fatal("activation does not bind physical API identity")
			}
		}
	}
	registry := openshellmiddleware.Config{Sandboxes: []openshellmiddleware.Sandbox{{ID: "sandbox-uuid", MASID: "mas", AgentID: "agent"}}}
	if err = r.EnsureResources(ctx, b, plan, material, runtime, registry, nil); err != nil {
		t.Fatal(err)
	}
	if err = c.Get(ctx, client.ObjectKeyFromObject(clientDep), clientDep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*original, clientDep.Spec.Template) {
		t.Fatal("registry-only publication rolled administrative client")
	}
}

func TestOpenShellKubeResourceCollisionDoesNotAdoptForeignDeployment(t *testing.T) {
	r, c, _, _ := fixture(t)
	r.Config.Installation = "installation"
	_ = rbacv1.AddToScheme(c.Scheme())
	ctx := context.Background()
	b := kube.Object(kube.BindingGVK, "team", "native-binding")
	b.SetUID("binding-uid")
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	material, err := r.Material(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	foreign := nativeopenshell.Deployment(b, "gateway", "foreign", "foreign")
	delete(foreign.Annotations, nativeopenshell.BindingUIDAnnotation)
	if err = c.Create(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	if err = r.EnsureResources(ctx, b, topology.Plan{Generation: strings.Repeat("a", 64)}, material, openShellResourceRuntime(), openshellmiddleware.Config{}, nil); err == nil || !strings.Contains(err.Error(), "ownership collision") {
		t.Fatal("foreign gateway adopted")
	}
	observed := &appsv1.Deployment{}
	if err = c.Get(ctx, client.ObjectKeyFromObject(foreign), observed); err != nil {
		t.Fatal(err)
	}
	if observed.Spec.Template.Spec.Containers[0].Image != "foreign" {
		t.Fatal("collision mutated foreign deployment")
	}
}

func fixture(t *testing.T) (*openruntime.Runtime, client.Client, *appsv1.Deployment, *unstructured.Unstructured) {
	c, cfg, dep := optest.Fixture(t)
	return &openruntime.Runtime{Client: c, Config: cfg}, c, dep, nil
}
