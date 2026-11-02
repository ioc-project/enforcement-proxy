package operator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func testMCPGuard(image string) corev1.Container {
	disabled, zero := false, int64(0)
	return corev1.Container{Name: "mcp-ingress-guard", Image: image, SecurityContext: &corev1.SecurityContext{RunAsUser: &zero, RunAsNonRoot: &disabled, AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"NET_ADMIN", "BPF"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}, AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined}}}
}
func TestMCPLoopbackKeepsPublicAddressAndGeneratesProtectedCluster(t *testing.T) {
	r, c, source, _ := fixture(t)
	source.Spec.Template.Spec.ServiceAccountName = "source"
	source.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "MCP_SERVER_URL", Value: "http://tools:8001/mcp"}}
	if err := c.Update(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	image := "guard@sha256:" + strings.Repeat("a", 64)
	runtime := &corev1.ConfigMap{}
	_ = c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "runtime"}, runtime)
	runtime.Data["MCP_GUARD_IMAGE"] = image
	_ = c.Update(context.Background(), runtime)
	target := source.DeepCopy()
	target.Name = "tools"
	target.UID = "tools-uid"
	target.ResourceVersion = ""
	target.Spec.Selector.MatchLabels = map[string]string{"app": "tools"}
	target.Spec.Template.Labels = map[string]string{"app": "tools"}
	target.Spec.Template.Spec.ServiceAccountName = "tools"
	target.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "MCP_SERVER_HOST", Value: "127.0.0.1"}, {Name: "MCP_SERVER_PORT", Value: "8001"}, {Name: "MCP_INGRESS_PORT", Value: "8002"}}
	target.Spec.Template.Spec.InitContainers = []corev1.Container{testMCPGuard(image)}
	if err := c.Create(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "tools", Namespace: "team"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "tools"}, Ports: []corev1.ServicePort{{Port: 8001, TargetPort: intstr.FromInt(8002)}}}}
	if err := c.Create(context.Background(), service); err != nil {
		t.Fatal(err)
	}
	// The fixture scheme needs native inventory types, never a running API server.
	addCanonicalSchemes(c)
	ids := reconciler.IdentityConfig{MASID: "canonical", Workloads: []reconciler.WorkloadIdentity{{Reference: "kubernetes:team/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "source-id"}, {Reference: "kubernetes:team/Deployment:tools", Kind: reconciler.MCPResource, MCPServerID: "tools-id"}}}
	profiles, _, err := r.buildCanonicalProfiles(context.Background(), "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(profiles["agent"], "outbound|8001||tools.team.svc.cluster.local") || !strings.Contains(profiles["tools"], "inbound|8002||") {
		t.Fatal("transparent Service/native cluster association changed")
	}
	raw, _ := json.Marshal(mcpLoopbackPatch(mcpLoopback{ListenerPort: 8002, BackendPort: 8001}))
	if !strings.Contains(string(raw), "127.0.0.1") || !strings.Contains(string(raw), "8001") {
		t.Fatal("missing explicit loopback backend")
	}
	service.Spec.Ports[0].TargetPort = intstr.FromInt(8001)
	_ = c.Update(context.Background(), service)
	if _, _, err := r.buildCanonicalProfiles(context.Background(), "team", ids); err == nil {
		t.Fatal("direct externally reachable backend accepted")
	}
}
func TestMCPLoopbackGuardRejectsRewrittenPrivilegedLoader(t *testing.T) {
	image := "guard@sha256:" + strings.Repeat("a", 64)
	guard := testMCPGuard(image)
	if !validMCPGuard(guard, image) {
		t.Fatal("qualified guard rejected")
	}
	for _, mutate := range []func(*corev1.Container){func(c *corev1.Container) { policy := corev1.ContainerRestartPolicyAlways; c.RestartPolicy = &policy }, func(c *corev1.Container) {
		c.Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"sh", "-c", "unqualified-hook"}}}}
	}, func(c *corev1.Container) { c.StartupProbe = &corev1.Probe{} }, func(c *corev1.Container) { c.LivenessProbe = &corev1.Probe{} }, func(c *corev1.Container) { c.ReadinessProbe = &corev1.Probe{} }, func(c *corev1.Container) { c.Image = "guard:latest" }, func(c *corev1.Container) { c.Args = []string{"arbitrary"} }, func(c *corev1.Container) {
		c.VolumeMounts = []corev1.VolumeMount{{Name: "credentials", MountPath: "/credentials"}}
	}, func(c *corev1.Container) {
		c.SecurityContext.Capabilities.Add = append(c.SecurityContext.Capabilities.Add, "SYS_ADMIN")
	}} {
		copy := guard.DeepCopy()
		mutate(copy)
		if validMCPGuard(*copy, image) {
			t.Fatal("modified privileged guard accepted")
		}
	}
}
func TestMCPLoopbackProbeRequiresActualLoopbackEndpoint(t *testing.T) {
	cfg := mcpLoopback{ListenerPort: 8002, BackendPort: 8001}
	for _, test := range []struct {
		address string
		port    int
		ok      bool
	}{{"127.0.0.1", 8001, true}, {"0.0.0.0", 8001, false}, {"127.0.0.1", 8002, false}} {
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{"route": map[string]interface{}{"cluster": "inbound|8002||", "host_rewrite_literal": "127.0.0.1:8001"}, "name": "inbound|8002||", "load_assignment": map[string]interface{}{"endpoints": []interface{}{map[string]interface{}{"lb_endpoints": []interface{}{map[string]interface{}{"endpoint": map[string]interface{}{"address": map[string]interface{}{"socket_address": map[string]interface{}{"address": test.address, "port_value": test.port}}}}}}}}}}})
		if validMCPLoopbackDump(raw, cfg) != test.ok {
			t.Fatalf("invalid actual upstream %s:%d", test.address, test.port)
		}
	}
}
func addCanonicalSchemes(c client.Client) {
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
}

func TestCanonicalProtectionCannotAuthorizeForeignGuardOrTokenAliases(t *testing.T) {
	disabled := false
	app := corev1.Container{Name: "app", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}
	pod := corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{app, {Name: "istio-proxy"}}, InitContainers: []corev1.Container{testMCPGuard("foreign@sha256:" + strings.Repeat("a", 64))}}}
	dep := &appsv1.Deployment{}
	if validateCanonicalPodProtection(pod, dep, "") == nil {
		t.Fatal("unrelated agent can authorize a privileged loader by declaring a digest")
	}
	pod.Spec.InitContainers = nil
	pod.Spec.Volumes = []corev1.Volume{{Name: "alias", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token"}}}}}}}
	pod.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "alias", MountPath: "/token", ReadOnly: true}}
	if validateCanonicalPodProtection(pod, dep, "") == nil {
		t.Fatal("application can alias the protected API token")
	}
}
