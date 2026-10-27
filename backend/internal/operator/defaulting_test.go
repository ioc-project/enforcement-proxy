package operator

import (
	"context"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"testing"
)

func TestAPIDefaultsDoNotBreakReconciliationOrCleanup(t *testing.T) {
	r, c, dep, _ := fixture(t)
	reconcile(t, r)
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	for i := range got.Spec.Template.Spec.InitContainers {
		got.Spec.Template.Spec.InitContainers[i].TerminationMessagePath = corev1.TerminationMessagePathDefault
		got.Spec.Template.Spec.InitContainers[i].TerminationMessagePolicy = corev1.TerminationMessageReadFile
	}
	mode := int32(0644)
	for i := range got.Spec.Template.Spec.Volumes {
		if v := got.Spec.Template.Spec.Volumes[i].ConfigMap; v != nil {
			v.DefaultMode = &mode
		}
		if v := got.Spec.Template.Spec.Volumes[i].Secret; v != nil {
			v.DefaultMode = &mode
		}
	}
	if err := c.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	if err := patchTemplate(got, BindingName("mas", "agent"), "new-hash", BindingName("mas", "agent")+"-profile", "", release(), runtimeValues()); err != nil {
		t.Fatalf("API defaults broke update: %v", err)
	}
	if err := removeTemplate(got, BindingName("mas", "agent")); err != nil {
		t.Fatalf("API defaults broke cleanup: %v", err)
	}
}
