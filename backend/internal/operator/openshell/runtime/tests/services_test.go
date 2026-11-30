// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	openruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/runtime"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func serviceRouteFixture(t *testing.T) (*openruntime.Runtime, client.Client, *unstructured.Unstructured, topology.Plan) {
	t.Helper()
	r, c, _, _ := fixture(t)
	b := kube.Object(kube.BindingGVK, "team", "binding")
	b.SetUID("binding-uid")
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "team", UID: "service-uid"}, Spec: corev1.ServiceSpec{
		Selector: map[string]string{"app": "source"},
		Ports: []corev1.ServicePort{
			{Name: "http", Protocol: corev1.ProtocolTCP, Port: 80, TargetPort: intstr.FromInt(8080)},
			{Name: "metrics", Protocol: corev1.ProtocolTCP, Port: 90, TargetPort: intstr.FromInt(9090)},
		},
	}}
	if err := c.Create(context.Background(), service); err != nil {
		t.Fatal(err)
	}
	return r, c, b, topology.Plan{Services: map[string]corev1.Service{service.Name: *service}, Tunnels: map[string]reconciler.OpenShellTunnel{
		"app:80": {LocalPort: 20000}, "app:90": {LocalPort: 20001},
	}}
}

func TestOpenShellRouteServicesRejectsShapeDrift(t *testing.T) {
	for name, change := range map[string]func(*corev1.Service){
		"shrink":  func(s *corev1.Service) { s.Spec.Ports = s.Spec.Ports[:1] },
		"reorder": func(s *corev1.Service) { s.Spec.Ports[0], s.Spec.Ports[1] = s.Spec.Ports[1], s.Spec.Ports[0] },
		"grow": func(s *corev1.Service) {
			s.Spec.Ports = append(s.Spec.Ports, corev1.ServicePort{Name: "extra", Port: 100})
		},
		"name":     func(s *corev1.Service) { s.Spec.Ports[0].Name = "other" },
		"number":   func(s *corev1.Service) { s.Spec.Ports[0].Port = 81 },
		"protocol": func(s *corev1.Service) { s.Spec.Ports[0].Protocol = corev1.ProtocolUDP },
		"target":   func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt(7777) },
		"selector": func(s *corev1.Service) { s.Spec.Selector = map[string]string{"app": "other"} },
	} {
		for _, alreadyRouted := range []bool{false, true} {
			stage := "original/"
			if alreadyRouted {
				stage = "routed/"
			}
			t.Run(stage+name, func(t *testing.T) {
				r, c, b, plan := serviceRouteFixture(t)
				ctx := context.Background()
				if alreadyRouted {
					if err := r.RouteServices(ctx, b, plan); err != nil {
						t.Fatal(err)
					}
				}
				original := plan.Services["app"]
				current := &corev1.Service{}
				if err := c.Get(ctx, client.ObjectKeyFromObject(&original), current); err != nil {
					t.Fatal(err)
				}
				change(current)
				if err := c.Update(ctx, current); err != nil {
					t.Fatal(err)
				}
				before := current.DeepCopy()
				if err := r.RouteServices(ctx, b, plan); err == nil {
					t.Fatal("stale routing plan accepted")
				}
				if err := c.Get(ctx, client.ObjectKeyFromObject(current), current); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(current, before) {
					t.Fatal("Service changed after drift was detected")
				}
				ledger := &corev1.ConfigMap{}
				if err := c.Get(ctx, client.ObjectKey{Namespace: b.GetNamespace(), Name: topology.ServiceLedgerName(b.GetName(), original.UID)}, ledger); err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(original)
				if err != nil || ledger.Data["service.json"] != string(raw) || ledger.Immutable == nil || !*ledger.Immutable {
					t.Fatal("protected original Service ledger changed", err)
				}
			})
		}
	}
}

type serviceRoutePatchClient struct {
	client.Client
	patch func(context.Context, client.Object, client.Patch, ...client.PatchOption) error
}

func (c *serviceRoutePatchClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	return c.patch(ctx, obj, patch, opts...)
}

func TestOpenShellRouteServicesRetriesWithoutChangingLedger(t *testing.T) {
	for _, lostAcknowledgement := range []bool{false, true} {
		name := "concurrent-edit"
		if lostAcknowledgement {
			name = "lost-acknowledgement"
		}
		t.Run(name, func(t *testing.T) {
			r, c, b, plan := serviceRouteFixture(t)
			ctx := context.Background()
			patches := 0
			r.Client = &serviceRoutePatchClient{Client: c, patch: func(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				patches++
				if patches == 1 && !lostAcknowledgement {
					current := &corev1.Service{}
					if err := c.Get(ctx, client.ObjectKeyFromObject(obj), current); err != nil {
						t.Fatal(err)
					}
					current.Annotations = map[string]string{"owner-note": "keep"}
					if err := c.Update(ctx, current); err != nil {
						t.Fatal(err)
					}
				}
				if err := c.Patch(ctx, obj, patch, opts...); err != nil {
					return err
				}
				if patches == 1 && lostAcknowledgement {
					return errors.New("lost acknowledgement")
				}
				return nil
			}}
			err := r.RouteServices(ctx, b, plan)
			if err == nil || !lostAcknowledgement && !apierrors.IsConflict(err) {
				t.Fatalf("first route should fail safely: %v", err)
			}
			ledger := &corev1.ConfigMap{}
			if err := c.Get(ctx, client.ObjectKey{Namespace: b.GetNamespace(), Name: topology.ServiceLedgerName(b.GetName(), "service-uid")}, ledger); err != nil {
				t.Fatal(err)
			}
			beforeLedger := ledger.DeepCopy()
			for i := 0; i < 2; i++ {
				if err := r.RouteServices(ctx, b, plan); err != nil {
					t.Fatal(err)
				}
			}
			wantPatches := 2
			if lostAcknowledgement {
				wantPatches = 1
			}
			if patches != wantPatches {
				t.Fatalf("idempotent retries patched %d times, want %d", patches, wantPatches)
			}
			current := &corev1.Service{}
			if err := c.Get(ctx, client.ObjectKey{Namespace: "team", Name: "app"}, current); err != nil {
				t.Fatal(err)
			}
			if current.Spec.Ports[0].TargetPort.IntVal != 20000 || current.Spec.Ports[1].TargetPort.IntVal != 20001 || !reflect.DeepEqual(current.Spec.Selector, topology.ClientSelector(b.GetName())) || current.Annotations[topology.ServiceLedgerAnnotation] != ledger.Name {
				t.Fatal("retry did not apply exact planned routing")
			}
			if !lostAcknowledgement && current.Annotations["owner-note"] != "keep" {
				t.Fatal("concurrent owner metadata was lost")
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(ledger), ledger); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ledger, beforeLedger) {
				t.Fatal("retry rewrote the original Service ledger")
			}
		})
	}
}

func TestOpenShellRouteServicesResumesProtectedDrainedService(t *testing.T) {
	r, c, b, plan := serviceRouteFixture(t)
	ctx := context.Background()
	if err := r.RouteServices(ctx, b, plan); err != nil {
		t.Fatal(err)
	}
	current := &corev1.Service{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: "team", Name: "app"}, current); err != nil {
		t.Fatal(err)
	}
	original := plan.Services["app"]
	current.Spec = *original.Spec.DeepCopy()
	current.Spec.Selector = topology.RetiredSelector(b.GetName())
	if err := c.Update(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err := r.RouteServices(ctx, b, plan); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(current), current); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(current.Spec.Selector, topology.ClientSelector(b.GetName())) || current.Spec.Ports[0].TargetPort.IntVal != 20000 || current.Spec.Ports[1].TargetPort.IntVal != 20001 {
		t.Fatal("protected drained Service was not routed again")
	}
}
