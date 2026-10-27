package operator

import (
	"context"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"testing"
)

func TestBoundaryProfileRequiresEnabledRuntimeBeforePatching(t *testing.T) {
	r, c, dep, _ := fixture(t)
	values := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "runtime"}, values); err != nil {
		t.Fatal(err)
	}
	values.Data["BOUNDARY_ACTIVITY_ENABLED"] = "false"
	if err := c.Update(context.Background(), values); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if len(got.Spec.Template.Spec.InitContainers) != 0 {
		t.Fatal("boundary profile patched without a publisher")
	}
}
