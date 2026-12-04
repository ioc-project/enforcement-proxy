// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

func TestUnsupportedCanonicalAdapterRejectedBeforeAnyWrite(t *testing.T) {
	for _, adapter := range []string{"shadi", "unknown", "", "Envoy"} {
		for _, staged := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/staged=%v", adapter, staged), func(t *testing.T) {
				ctx := context.Background()
				makeFixture := fixture.CanonicalInputFixture
				if staged {
					makeFixture = fixture.CanonicalStageFixture
				}
				r, c, _, source := makeFixture(t)
				source.Data["adapter"] = adapter
				// Neither malformed identity nor namespace transition may write
				// suspension/retirement state before adapter validation.
				source.Data["identity.yaml"] = "[invalid"
				source.Data["namespace"] = "elsewhere"
				if err := c.Update(ctx, source); err != nil {
					t.Fatal(err)
				}
				r.Client = &noWriteClient{Client: c, t: t}
				if _, err := r.Reconcile(ctx, identityRequest(r, source.Name)); err == nil || !strings.Contains(err.Error(), "unsupported canonical adapter") {
					t.Fatalf("expected explicit unsupported adapter error: %v", err)
				}
			})
		}
	}
}

func TestLegacyAdapterBindingRequiresExplicitMigration(t *testing.T) {
	for _, adapter := range []string{"envoy", "openshell"} {
		for _, owner := range []string{"operator/installation", ""} {
			for _, marker := range []string{"name", "credential-epoch"} {
				for _, deleted := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/%s/deleted=%v", adapter, owner, marker, deleted), func(t *testing.T) {
						ctx := context.Background()
						r, c, dep, source := fixture.CanonicalInputFixture(t)
						source.Data["adapter"] = adapter
						if err := c.Update(ctx, source); err != nil {
							t.Fatal(err)
						}
						name := fixture.BindingName(source.Name, dep.Name)
						annotations := map[string]string{kube.SourceAnnotation: source.Name, kube.InstallationAnnotation: owner}
						if marker == "name" {
							name = "ioc-shadi-legacy"
						} else {
							annotations["ioc.cisco.com/shadi-credential-epoch"] = "1"
						}
						binding := fixture.Object(fixture.BindingGVK, dep.Namespace, name)
						binding.SetUID("legacy-binding")
						binding.SetAnnotations(annotations)
						binding.SetFinalizers([]string{fixture.Finalizer, "foreign.example/keep"})
						binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "workloadName": dep.Name, "configurationHash": "legacy-generation"}
						if err := c.Create(ctx, binding); err != nil {
							t.Fatal(err)
						}
						if deleted {
							for _, obj := range []client.Object{source, binding, dep} {
								if err := c.Delete(ctx, obj); err != nil {
									t.Fatal(err)
								}
							}
						}
						r.Client = &noWriteClient{Client: c, t: t}
						if _, err := r.Reconcile(ctx, identityRequest(r, source.Name)); err == nil || !strings.Contains(err.Error(), "explicit retirement or migration") {
							t.Fatalf("expected migration boundary: %v", err)
						}
					})
				}
			}
		}
	}
}

func TestUnsupportedAdapterCannotTriggerOpenShellFinalization(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalInputFixture(t)
	source.Data["adapter"] = "shadi"
	if err := c.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, "retiring-openshell")
	binding.SetAnnotations(map[string]string{kube.SourceAnnotation: source.Name, kube.InstallationAnnotation: kube.InstallationOwner(r.Config), "ioc.cisco.com/openshell-source": "true"})
	binding.SetFinalizers([]string{fixture.Finalizer})
	if err := c.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	r.Client = &noWriteClient{Client: c, t: t}
	if _, err := r.Reconcile(ctx, identityRequest(r, source.Name)); err == nil || !strings.Contains(err.Error(), "unsupported canonical adapter") {
		t.Fatalf("unsupported input triggered finalization: %v", err)
	}
}

func TestForeignLegacyBindingDoesNotBlockOwnedEnvoy(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalInputFixture(t)
	foreign := fixture.Object(fixture.BindingGVK, dep.Namespace, "ioc-shadi-foreign")
	foreign.SetAnnotations(map[string]string{kube.SourceAnnotation: source.Name, kube.InstallationAnnotation: "operator/other-installation", "ioc.cisco.com/shadi-credential-epoch": "1"})
	if err := c.Create(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	before := foreign.DeepCopy()
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(foreign), foreign); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(foreign, before) {
		t.Fatal("foreign legacy binding was changed")
	}
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal("foreign tombstone prevented owned adoption", err)
	}
}

type noWriteClient struct {
	client.Client
	t *testing.T
}

func (c *noWriteClient) Create(context.Context, client.Object, ...client.CreateOption) error {
	c.t.Fatal("unexpected Create before rejection")
	return nil
}
func (c *noWriteClient) Update(context.Context, client.Object, ...client.UpdateOption) error {
	c.t.Fatal("unexpected Update before rejection")
	return nil
}
func (c *noWriteClient) Patch(context.Context, client.Object, client.Patch, ...client.PatchOption) error {
	c.t.Fatal("unexpected Patch before rejection")
	return nil
}
func (c *noWriteClient) Delete(context.Context, client.Object, ...client.DeleteOption) error {
	c.t.Fatal("unexpected Delete before rejection")
	return nil
}
func (c *noWriteClient) DeleteAllOf(context.Context, client.Object, ...client.DeleteAllOfOption) error {
	c.t.Fatal("unexpected DeleteAllOf before rejection")
	return nil
}
func (c *noWriteClient) Status() client.SubResourceWriter {
	c.t.Fatal("unexpected Status write before rejection")
	return c.Client.Status()
}
