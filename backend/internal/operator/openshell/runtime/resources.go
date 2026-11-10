// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

// Immutable files are content-addressed. Administrative clients only roll when
// their receipt changes; publishing registry routes does not interrupt exec.
func (r *Runtime) EnsureResources(ctx context.Context, b *unstructured.Unstructured, plan topology.Plan, m nativeopenshell.Material, runtime map[string]string, registry openshellmiddleware.Config, receipt []byte) error {
	if r.Config.Installation == "" || !common.Digest.MatchString(plan.Generation) {
		return fmt.Errorf("OpenShell resources require protected installation and source generation")
	}
	config, err := nativeopenshell.GatewayConfig(m, runtime)
	if err != nil {
		return err
	}
	if m.Trust == nil || m.Name != b.GetName() || m.Namespace != b.GetNamespace() || m.Trust.Annotations[nativeopenshell.BindingUIDAnnotation] != string(b.GetUID()) {
		return fmt.Errorf("OpenShell resources require persisted binding trust")
	}
	if _, err = nativeopenshell.ValidateTrust(m.Trust.Data, m.Name, m.Namespace); err != nil {
		return err
	}
	registry.GatewayID = m.GatewayID
	registry.Audience = m.Audience
	registry.PublicKeyFile = "/run/openshell-trust/public.pem"
	registry.Activation = &runtimegate.Reference{Kubernetes: &runtimegate.KubernetesConfig{Namespace: m.Namespace, Binding: m.Name, BindingUID: string(b.GetUID()), Epoch: r.Config.Installation + ":" + string(b.GetUID()), Generation: plan.Generation, PodUIDPath: "/etc/sidecar/pod/uid", TokenPath: "/etc/sidecar/api/token", CAPath: "/etc/sidecar/api/ca.crt"}}
	if err = registry.Validate(); err != nil {
		return fmt.Errorf("invalid generated OpenShell registry")
	}
	registryRaw, err := json.Marshal(registry)
	if err != nil {
		return err
	}
	if len(receipt) == 0 {
		receipt = []byte(fmt.Sprintf(`{"gateway":{"gateway":"kubernetes","endpoint":%q},"sandboxes":{},"tunnels":{}}`, "https://"+m.Name+"-gateway."+m.Namespace+".svc:8080"))
	}
	if !json.Valid(receipt) || len(receipt) > 1024*1024 || len(registryRaw) > 1024*1024 || len(config) > 1024*1024 {
		return fmt.Errorf("OpenShell immutable publication exceeds limit or is invalid")
	}
	gatewayCM := m.Name + "-gateway-" + common.Hash([]byte(config))[:16]
	registryCM := m.Name + "-registry-" + common.Hash(registryRaw)[:16]
	receiptSecret := m.Name + "-client-" + common.Hash(receipt)[:16]
	ca := &corev1.Secret{ObjectMeta: nativeopenshell.ObjectMeta(b, m.Name+"-supervisor-ca"), Immutable: boolPointer(true), Data: map[string][]byte{"ca.crt": m.Trust.Data["ca.crt"]}}
	files := []client.Object{ca, &corev1.ConfigMap{ObjectMeta: nativeopenshell.ObjectMeta(b, gatewayCM), Immutable: boolPointer(true), Data: map[string]string{"gateway.toml": config}}, &corev1.ConfigMap{ObjectMeta: nativeopenshell.ObjectMeta(b, registryCM), Immutable: boolPointer(true), Data: map[string]string{"middleware.json": string(registryRaw)}}, &corev1.Secret{ObjectMeta: nativeopenshell.ObjectMeta(b, receiptSecret), Immutable: boolPointer(true), Data: map[string][]byte{"receipt.json": receipt}}}
	// Validate every name collision before publishing or starting any process.
	for _, obj := range files {
		if err = r.CheckOwned(ctx, b, obj); err != nil {
			return err
		}
	}
	middlewareSA := m.Name + "-middleware"
	access := []client.Object{
		&corev1.ServiceAccount{ObjectMeta: nativeopenshell.ObjectMeta(b, middlewareSA), AutomountServiceAccountToken: boolPointer(false)},
		&corev1.ServiceAccount{ObjectMeta: nativeopenshell.ObjectMeta(b, m.Name+"-client"), AutomountServiceAccountToken: boolPointer(false)},
		&rbacv1.Role{ObjectMeta: nativeopenshell.ObjectMeta(b, middlewareSA), Rules: []rbacv1.PolicyRule{{APIGroups: []string{kube.BindingGVK.Group}, Resources: []string{"mediationbindings"}, ResourceNames: []string{m.Name}, Verbs: []string{"get"}}}},
		&rbacv1.RoleBinding{ObjectMeta: nativeopenshell.ObjectMeta(b, middlewareSA), RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: middlewareSA}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: middlewareSA, Namespace: m.Namespace}}},
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: nativeopenshell.ObjectMeta(b, m.Name+"-gateway"), Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}}
	pvc.Annotations["helm.sh/resource-policy"] = "keep"
	gateway := nativeopenshell.Deployment(b, "gateway", runtime["OPENSHELL_GATEWAY_IMAGE"], common.Hash([]byte(config)))
	gateway.Spec.Strategy.Type = appsv1.RecreateDeploymentStrategyType
	gp := &gateway.Spec.Template.Spec
	gp.ServiceAccountName = runtime["OPENSHELL_GATEWAY_SERVICE_ACCOUNT"]
	gp.AutomountServiceAccountToken = boolPointer(true)
	gc := &gp.Containers[0]
	gc.Name = "openshell-gateway"
	gc.Args = []string{"--config", "/run/ioc/gateway.toml"}
	// ConfigMaps are immutable and content-addressed; mount the key as a regular
	// file because the upstream gateway rejects symlink configuration paths.
	gc.VolumeMounts = []corev1.VolumeMount{{Name: "trust", MountPath: "/run/openshell-trust", ReadOnly: true}, {Name: "config", MountPath: "/run/ioc/gateway.toml", SubPath: "gateway.toml", ReadOnly: true}, {Name: "state", MountPath: "/var/lib/openshell"}, {Name: "tmp", MountPath: "/tmp"}}
	gc.Env = []corev1.EnvVar{{Name: "OPENSHELL_DB_URL", Value: "sqlite:/var/lib/openshell/gateway.db?mode=rwc"}, {Name: "OPENSHELL_TELEMETRY_ENABLED", Value: "false"}, {Name: "XDG_DATA_HOME", Value: "/var/lib/openshell"}, {Name: "HOME", Value: "/tmp"}, {Name: "OPENSHELL_GATEWAY_CREDENTIAL_KEY_ENCRYPTION_KEY", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: m.Trust.Name}, Key: "credential-kek"}}}}
	gc.Ports = []corev1.ContainerPort{{Name: "grpc", ContainerPort: 8080}, {Name: "health", ContainerPort: 8081}}
	gc.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/readyz", Port: intstr.FromInt(8081)}}, PeriodSeconds: 2, TimeoutSeconds: 1}
	gp.Volumes = append(gp.Volumes, nativeopenshell.SecretProjection("trust", m.Trust.Name, map[string]string{"ca.crt": "ca.crt", "gateway.crt": "gateway.crt", "gateway.key": "gateway.key", "signing.pem": "signing.pem", "public.pem": "public.pem", "kid": "kid"}), nativeopenshell.ConfigMapVolume("config", gatewayCM), corev1.Volume{Name: "state", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvc.Name}}})
	admin := nativeopenshell.Deployment(b, "client", runtime["OPENSHELL_CLIENT_IMAGE"], plan.Generation)
	ap := &admin.Spec.Template.Spec
	ap.ServiceAccountName = m.Name + "-client"
	ac := &ap.Containers[0]
	ac.Name = "ioc-openshell-client"
	ac.Command = []string{"python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--kubernetes-client", "/run/ioc/receipt.json"}
	shadiadapter.SetEnvironment(ac, map[string]string{"XDG_CONFIG_HOME": "/tmp/openshell-cli", "HOME": "/tmp"})
	ac.VolumeMounts = []corev1.VolumeMount{{Name: "trust", MountPath: "/run/openshell-cli", ReadOnly: true}, {Name: "receipt", MountPath: "/run/ioc", ReadOnly: true}, {Name: "tmp", MountPath: "/tmp"}}
	ac.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--healthcheck", "/run/ioc/receipt.json"}}}, PeriodSeconds: 2, TimeoutSeconds: 6}
	ap.Volumes = append(ap.Volumes, nativeopenshell.SecretProjection("trust", m.Trust.Name, map[string]string{"ca.crt": "openshell/gateways/kubernetes/mtls/ca.crt", "client.crt": "openshell/gateways/kubernetes/mtls/tls.crt", "client.key": "openshell/gateways/kubernetes/mtls/tls.key"}), nativeopenshell.SecretProjection("receipt", receiptSecret, map[string]string{"receipt.json": "receipt.json"}))
	admin.Spec.Template.Annotations["ioc.cisco.com/receipt-sha256"] = common.Hash(receipt)
	middleware := nativeopenshell.Deployment(b, "middleware", runtime["OPENSHELL_MIDDLEWARE_IMAGE"], plan.Generation)
	mp := &middleware.Spec.Template.Spec
	mp.ServiceAccountName = middlewareSA
	mc := &mp.Containers[0]
	mc.Name = "ioc-openshell-middleware"
	values := map[string]string{}
	for key, value := range runtime {
		if strings.HasPrefix(key, "CF_ENFORCEMENT_") || strings.HasPrefix(key, "AUDIT_") || key == "MAX_MEDIATED_BODY_BYTES" || key == "LOG_FORMAT" || key == "LOG_LEVEL" {
			values[key] = value
		}
	}
	for key, value := range map[string]string{"ENFORCEMENT_FAILURE_POSTURE": "fail_closed", "OPENSHELL_MIDDLEWARE_TIMEOUT": "3s", "OPENSHELL_MIDDLEWARE_CONFIG": "/run/ioc/middleware.json", "OPENSHELL_MIDDLEWARE_ADDRESS": ":15090", "OPENSHELL_MIDDLEWARE_TLS_CERT_FILE": "/run/openshell-trust/middleware.crt", "OPENSHELL_MIDDLEWARE_TLS_KEY_FILE": "/run/openshell-trust/middleware.key", "OPENSHELL_MIDDLEWARE_TLS_CA_FILE": "/run/openshell-trust/ca.crt", "OPENSHELL_MIDDLEWARE_TLS_SERVER_NAME": m.Name + "-middleware." + m.Namespace + ".svc"} {
		values[key] = value
	}
	shadiadapter.SetEnvironment(mc, values)
	mc.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/ioc-openshell-middleware", "--healthcheck"}}}, PeriodSeconds: 2, TimeoutSeconds: 5}
	mc.VolumeMounts = []corev1.VolumeMount{{Name: "trust", MountPath: "/run/openshell-trust", ReadOnly: true}, {Name: "config", MountPath: "/run/ioc", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}, {Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "tmp", MountPath: "/tmp"}}
	mp.Volumes = append(mp.Volumes, nativeopenshell.SecretProjection("trust", m.Trust.Name, map[string]string{"ca.crt": "ca.crt", "middleware.crt": "middleware.crt", "middleware.key": "middleware.key", "public.pem": "public.pem"}), nativeopenshell.ConfigMapVolume("config", registryCM))
	mp.Volumes = append(mp.Volumes, shadiadapter.APIVolumes()...)
	middleware.Spec.Template.Annotations["ioc.cisco.com/registry-sha256"] = common.Hash(registryRaw)
	if trust := runtime["OPENSHELL_CF_TLS_SECRET"]; trust != "" {
		if !kube.SafeName(trust) {
			return fmt.Errorf("invalid CF trust Secret reference")
		}
		mp.Volumes = append(mp.Volumes, nativeopenshell.SecretProjection("cf-trust", trust, map[string]string{"ca.crt": "ca.crt", "tls.crt": "tls.crt", "tls.key": "tls.key"}))
		mc.VolumeMounts = append(mc.VolumeMounts, corev1.VolumeMount{Name: "cf-trust", MountPath: "/run/cfn-tls", ReadOnly: true})
	}
	clientPorts := []corev1.ServicePort{}
	keys := make([]string, 0, len(plan.Tunnels))
	for key := range plan.Tunnels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		port := plan.Tunnels[key].LocalPort
		if port < 1024 || port > 65535 {
			return fmt.Errorf("invalid OpenShell client tunnel port")
		}
		clientPorts = append(clientPorts, corev1.ServicePort{Name: fmt.Sprintf("forward-%d", i), Port: int32(port), TargetPort: intstr.FromInt(port)})
	}
	// Kubernetes Services require a port even during empty bootstrap.
	if len(clientPorts) == 0 {
		clientPorts = []corev1.ServicePort{{Name: "reserved", Port: 19999, TargetPort: intstr.FromInt(19999)}}
	}
	objects := append(files, access...)
	objects = append(objects, pvc, gateway, admin, middleware, nativeopenshell.Service(b, "gateway", []corev1.ServicePort{{Name: "grpc", Port: 8080, TargetPort: intstr.FromInt(8080)}, {Name: "health", Port: 8081, TargetPort: intstr.FromInt(8081)}}), nativeopenshell.Service(b, "middleware", []corev1.ServicePort{{Name: "grpc", Port: 15090, TargetPort: intstr.FromInt(15090)}}), nativeopenshell.Service(b, "client", clientPorts))
	for _, obj := range objects {
		if err = r.CheckOwned(ctx, b, obj); err != nil {
			return err
		}
	}
	for _, obj := range objects {
		if err = r.UpsertObject(ctx, b, obj); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) EnsureGatewayIngress(ctx context.Context, namespace, binding string) error {
	tcp := corev1.ProtocolTCP
	port := intstr.FromInt(2222)
	p := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: binding + "-ssh", Namespace: namespace, Labels: map[string]string{kube.OwnerLabel: binding}}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"openshell.ai/boundary-role": "supervisor", "openshell.ai/gateway-id": binding}}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{kube.OwnerLabel: binding, "ioc.cisco.com/openshell-role": "gateway"}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}}}}}}
	return kube.UpsertAdapterObject(ctx, r, p, binding)
}
