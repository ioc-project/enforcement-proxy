// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type custodyDeleteClient struct {
	client.Client
	t         *testing.T
	binding   types.NamespacedName
	deletions int
}

func (c *custodyDeleteClient) Delete(ctx context.Context, object client.Object, options ...client.DeleteOption) error {
	b := Object(BindingGVK, c.binding.Namespace, c.binding.Name)
	if err := c.Get(ctx, c.binding, b); err != nil {
		c.t.Fatal(err)
	}
	revoked, _, _ := unstructured.NestedBool(b.Object, "status", "runtimeGate", "revoked")
	if !revoked || b.GetAnnotations()[shadiCredentialEpoch] != "2" {
		c.t.Fatal("host credentials deleted before admission revocation and durable identity rotation")
	}
	c.deletions++
	return c.Client.Delete(ctx, object, options...)
}
func TestSHADiHostCustodyCleanupRevokesRotatesAndPreservesUnrelatedSecrets(t *testing.T) {
	r, c, _, _ := fixture(t)
	ctx := context.Background()
	generation := hash([]byte("prior-generation"))
	name := "binding"
	b := Object(BindingGVK, "team", name)
	b.SetUID("binding-uid")
	b.SetAnnotations(map[string]string{shadiCredentialEpoch: "1"})
	b.Object["spec"] = map[string]interface{}{"configurationHash": generation}
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	directory := shadiDirectoryName(name, generation, "planner-host")
	meta := metav1.ObjectMeta{Name: directory, Namespace: "team", Labels: map[string]string{ownerLabel: name}, Annotations: map[string]string{hashAnnotation: generation}}
	exposed := &corev1.Secret{ObjectMeta: meta, Immutable: boolPointer(true), Data: map[string][]byte{"seed": []byte("unit-test-seed"), "did": []byte("unit-test-did"), "members": []byte("unit-test-members")}}
	public := &corev1.ConfigMap{ObjectMeta: meta, Immutable: boolPointer(true), Data: map[string]string{"host.json": "{}"}}
	for _, object := range []client.Object{exposed, public} {
		if err := c.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	unrelated := exposed.DeepCopy()
	unrelated.Name = "application-data"
	unrelated.ResourceVersion = ""
	unowned := exposed.DeepCopy()
	unowned.Name = shadiDirectoryName("different-binding", generation, "host")
	unowned.Labels = map[string]string{ownerLabel: "different-binding"}
	unowned.ResourceVersion = ""
	verifier := exposed.DeepCopy()
	verifier.Name = shadiDirectoryName(name, generation, "verifier")
	verifier.Data = map[string][]byte{"ca.crt": []byte("unit-test-public-ca"), "client.key": []byte("unit-test-verifier-key")}
	verifier.ResourceVersion = ""
	protected := exposed.DeepCopy()
	protected.Namespace = r.Config.Namespace
	protected.Name = "protected-material"
	protected.ResourceVersion = ""
	for _, object := range []client.Object{unrelated, unowned, verifier, protected} {
		if err := c.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	checking := &custodyDeleteClient{Client: c, t: t, binding: types.NamespacedName{Namespace: "team", Name: name}}
	r.Client = checking
	removed, err := r.retirePublishedSHADiHosts(ctx, b)
	if err != nil || !removed || checking.deletions != 2 {
		t.Fatalf("retirement incomplete: removed=%v deletes=%d err=%v", removed, checking.deletions, err)
	}
	if err = c.Get(ctx, client.ObjectKeyFromObject(exposed), &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Fatal("exposed host credential remains in workload namespace")
	}
	for _, object := range []*corev1.Secret{unrelated, unowned, verifier, protected} {
		if err = c.Get(ctx, client.ObjectKeyFromObject(object), &corev1.Secret{}); err != nil {
			t.Fatal("unrelated/protected secret removed", err)
		}
	}
	removed, err = r.retirePublishedSHADiHosts(ctx, b)
	if err != nil || removed || b.GetAnnotations()[shadiCredentialEpoch] != "2" {
		t.Fatal("stable cleanup rotated credentials again")
	}
}
func TestSHADiHostDirectoryCanNeverBePublishedAsNamespaceSecret(t *testing.T) {
	r, c, _, _ := fixture(t)
	files := map[string][]byte{"hosts/host/host.json": []byte("{}"), "hosts/host/seed": []byte("unit-test-only")}
	if err := r.publishSHADiDirectory(context.Background(), "team", "binding", hash([]byte("generation")), "host", "hosts/host/", files); err == nil {
		t.Fatal("trusted host material exposed through a workload-namespace Secret")
	}
	secrets := &corev1.SecretList{}
	if err := c.List(context.Background(), secrets, client.InNamespace("team")); err != nil || len(secrets.Items) != 0 {
		t.Fatal("host publication had side effects")
	}
}

func TestSHADiHostCustodyCleanupOnRemovedOrInvalidIdentitySource(t *testing.T) {
	for _, action := range []string{"removed", "invalid"} {
		t.Run(action, func(t *testing.T) {
			r, c, _, _ := fixture(t)
			r.Config.WorkloadNamespaces = []string{"team"}
			ctx := context.Background()
			generation := hash([]byte("obsolete-host-generation"))
			binding := Object(BindingGVK, "team", "binding")
			binding.SetUID("binding-uid")
			binding.SetAnnotations(map[string]string{canonicalSourceAnnotation: "source", shadiCredentialEpoch: "1"})
			binding.Object["spec"] = map[string]interface{}{"configurationHash": generation, "workloadName": "removed-workload"}
			if err := c.Create(ctx, binding); err != nil {
				t.Fatal(err)
			}
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: shadiDirectoryName(binding.GetName(), generation, "host"), Namespace: "team", Labels: map[string]string{ownerLabel: binding.GetName()}, Annotations: map[string]string{hashAnnotation: generation}}, Immutable: boolPointer(true), Data: map[string][]byte{"seed": []byte("unit-test-seed"), "did": []byte("unit-test-did"), "members": []byte("unit-test-members")}}
			if err := c.Create(ctx, secret); err != nil {
				t.Fatal(err)
			}
			unrelated := secret.DeepCopy()
			unrelated.Name = "application-secret"
			unrelated.ResourceVersion = ""
			if err := c.Create(ctx, unrelated); err != nil {
				t.Fatal(err)
			}
			var err error
			if action == "removed" {
				err = r.retireCanonical(ctx, "source", nil)
			} else {
				err = r.suspendCanonical(ctx, "source", "InvalidIdentityConfiguration")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = c.Get(ctx, client.ObjectKeyFromObject(secret), &corev1.Secret{}); !apierrors.IsNotFound(err) {
				t.Fatal("retired or invalid identity retained published host credentials", err)
			}
			if err = c.Get(ctx, client.ObjectKeyFromObject(unrelated), &corev1.Secret{}); err != nil {
				t.Fatal("cleanup removed unrelated application secret", err)
			}
			if err = c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked")
			if !revoked || binding.GetAnnotations()[shadiCredentialEpoch] != "2" {
				t.Fatal("retired source did not revoke and rotate the exposed identity generation")
			}
		})
	}
}
