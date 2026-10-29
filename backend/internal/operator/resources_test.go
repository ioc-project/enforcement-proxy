package operator

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"encoding/json"
	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"
)

func TestSharedProxyConfigPreservesLaterForeignChanges(t *testing.T) {
	_, _, dep, _ := fixture(t)
	binding := BindingName("mas", "agent")
	values := runtimeValues()
	values["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	if err := patchTemplate(dep, binding, "hash", binding+"-profile", "", release(), values); err != nil {
		t.Fatal(err)
	}
	var config map[string]interface{}
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations["proxy.istio.io/config"]), &config)
	config["holdApplicationUntilProxyStarts"] = true
	config["proxyMetadata"].(map[string]interface{})["FOREIGN_LATER"] = "keep"
	raw, _ := json.Marshal(config)
	dep.Spec.Template.Annotations["proxy.istio.io/config"] = string(raw)
	delete(values, "ENFORCEMENT_FAILURE_POSTURE")
	if err := patchTemplate(dep, binding, "new-hash", binding+"-profile", "", release(), values); err != nil {
		t.Fatal(err)
	}
	if err := removeTemplate(dep, binding); err != nil {
		t.Fatal(err)
	}
	config = nil
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations["proxy.istio.io/config"]), &config)
	if config["holdApplicationUntilProxyStarts"] != true {
		t.Fatal("foreign proxy option lost")
	}
	metadata := config["proxyMetadata"].(map[string]interface{})
	if len(metadata) != 1 || metadata["FOREIGN_LATER"] != "keep" {
		t.Fatalf("owned runtime leaked after de-adoption: %v", metadata)
	}
}

func TestRemovedRuntimeOptionCannotSurviveInProxyAnnotation(t *testing.T) {
	_, _, dep, _ := fixture(t)
	binding := BindingName("mas", "agent")
	values := runtimeValues()
	values["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	if err := patchTemplate(dep, binding, "hash", binding+"-profile", "", release(), values); err != nil {
		t.Fatal(err)
	}
	delete(values, "ENFORCEMENT_FAILURE_POSTURE")
	if err := patchTemplate(dep, binding, "new-hash", binding+"-profile", "", release(), values); err != nil {
		t.Fatal(err)
	}
	var config struct {
		Metadata map[string]string `json:"proxyMetadata"`
	}
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations["proxy.istio.io/config"]), &config)
	if _, exists := config.Metadata["ENFORCEMENT_FAILURE_POSTURE"]; exists {
		t.Fatal("removed fail_open runtime option still overrides the default posture")
	}
}

func TestSupportedIstioNamedAnnotationsPreserveForeignEntries(t *testing.T) {
	_, _, dep, _ := fixture(t)
	dep.Spec.Template.Annotations[userVolume] = `{"foreign":{"emptyDir":{}}}`
	dep.Spec.Template.Annotations[userMount] = `{"foreign":{"mountPath":"/foreign","readOnly":true}}`
	binding := BindingName("mas", "agent")
	if err := patchTemplate(dep, binding, "hash", binding+"-profile", "", release(), runtimeValues()); err != nil {
		t.Fatal(err)
	}
	var values map[string]map[string]interface{}
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[userMount]), &values); err != nil {
		t.Fatalf("unsupported injection annotation: %v", err)
	}
	values["later"] = map[string]interface{}{"mountPath": "/later"}
	raw, _ := json.Marshal(values)
	dep.Spec.Template.Annotations[userMount] = string(raw)
	if err := patchTemplate(dep, binding, "new-hash", binding+"-profile", "", release(), runtimeValues()); err != nil {
		t.Fatal(err)
	}
	if err := removeTemplate(dep, binding); err != nil {
		t.Fatal(err)
	}
	values = nil
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[userMount]), &values); err != nil {
		t.Fatal(err)
	}
	if len(values) != 2 || values["foreign"]["mountPath"] != "/foreign" || values["later"]["mountPath"] != "/later" {
		t.Fatalf("foreign annotations changed: %v", values)
	}
}

func TestOperatorUsesActiveSpanBridgeAndPreservesOriginalCarrier(t *testing.T) {
	objects := desiredResources("team", "binding", nil, Config{Release: release(), TelemetryProvider: "otel"})
	for _, object := range objects {
		raw, _ := json.Marshal(object.Object)
		if object.GetKind() == "EnvoyFilter" {
			text := string(raw)
			for _, want := range []string{"envoy.extensions.filters.http.header_mutation", "%TRACE_ID%", "%SPAN_ID%", "OVERWRITE_IF_EXISTS_OR_ADD", `active_span_bridge\":true`} {
				if !strings.Contains(text, want) {
					t.Fatalf("missing %s: %s", want, text)
				}
			}
			if strings.Contains(text, "traceparent\"") {
				t.Fatalf("bridge fabricates transport carrier: %s", text)
			}
		}
		if object.GetKind() == "WasmPlugin" && !strings.Contains(string(raw), `"pluginConfig":{"mode":"preserve"}`) {
			t.Fatalf("Wasm still invents independent trace: %s", raw)
		}
	}
}

func TestQualificationRejectsIndependentWasmTraceWithoutActiveSpanBridge(t *testing.T) {
	wasm := map[string]interface{}{"name": "binding-traceparent.team", "typed_config": map[string]interface{}{"config": map[string]interface{}{"vm_config": map[string]interface{}{"code": map[string]interface{}{"local": map[string]interface{}{"filename": "/etc/sidecar/wasm/ioc_traceparent.wasm"}}}}}}
	goFilter := func(direction string) map[string]interface{} {
		return map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}}
	}
	raw, _ := json.Marshal(map[string]interface{}{"http_filters": []interface{}{wasm, goFilter("inbound"), goFilter("outbound"), map[string]interface{}{"name": "envoy.filters.http.router"}}})
	if validFilterChains(raw, "binding") {
		t.Fatal("old independent trace synthesis chain qualified")
	}
}

func TestBridgeQualificationRejectsSpoofableMutation(t *testing.T) {
	for _, kind := range []string{"append", "omit-empty-overwrite", "caller-value"} {
		filter := bridgeTestFilter()
		config := filter["typed_config"].(map[string]interface{})
		append := config["mutations"].(map[string]interface{})["request_mutations"].([]interface{})[0].(map[string]interface{})["append"].(map[string]interface{})
		switch kind {
		case "append":
			append["append_action"] = "APPEND_IF_EXISTS_OR_ADD"
		case "omit-empty-overwrite":
			delete(append, "keep_empty_value")
		case "caller-value":
			append["header"].(map[string]interface{})["value"] = "%REQ(x-ioc-active-trace-id)%"
		}
		if validActiveSpanBridge(filter) {
			t.Fatalf("spoofable %s mutation qualified", kind)
		}
	}
}

func TestQualificationRequiresOrderedLoadedFiltersAndJournalEvidence(t *testing.T) {
	dump := func(filters []interface{}) []byte {
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{"http_filters": filters}}})
		return raw
	}
	wasm := map[string]interface{}{"name": "binding-traceparent.team", "typed_config": map[string]interface{}{"config": map[string]interface{}{"configuration": map[string]interface{}{"value": `{"mode":"preserve"}`}, "vm_config": map[string]interface{}{"code": map[string]interface{}{"local": map[string]interface{}{"filename": "/etc/sidecar/wasm/ioc_traceparent.wasm"}}}}}}
	goFilter := func(direction string) map[string]interface{} {
		return map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"local_workload_binding":` + fmt.Sprint(direction == "outbound") + `,"active_span_bridge":true,"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}}
	}
	router := map[string]interface{}{"name": "envoy.filters.http.router"}
	for _, tc := range []struct {
		name    string
		filters []interface{}
		valid   bool
	}{
		{"both directions", []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), goFilter("outbound"), router}, true},
		{"missing native origin", []interface{}{wasm, bridgeTestFilter(), goFilter("inbound"), goFilter("outbound"), router}, false},
		{"one direction only", []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), router}, false},
		{"wrong order", []interface{}{goFilter("inbound"), wasm, router}, false},
		{"no wasm", []interface{}{goFilter("inbound"), router}, false},
		{"no go", []interface{}{wasm, router}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validFilterChains(dump(tc.filters), "binding"); got != tc.valid {
				t.Fatalf("qualified=%v", got)
			}
		})
	}
	for _, tc := range []struct {
		name                      string
		stateless, stateful, want bool
	}{{"fresh handshake", true, true, true}, {"tickets enabled", false, true, false}, {"stateful cache enabled", true, false, false}, {"both enabled", false, false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			tls := map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext", "require_client_certificate": true, "disable_stateless_session_resumption": tc.stateless, "disable_stateful_session_resumption": tc.stateful}
			raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{"filter_chains": []interface{}{map[string]interface{}{"transport_socket": map[string]interface{}{"typed_config": tls}, "http_filters": []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), goFilter("outbound"), router}}}}}})
			if got := validFilterChains(raw, "binding"); got != tc.want {
				t.Fatalf("qualification=%v want %v", got, tc.want)
			}
			if !validFilterChains(raw, "binding", false) {
				t.Fatal("outbound-only profile requires unrelated inbound TLS resumption settings")
			}
		})
	}
	if _, journal := runtimeReadiness([]byte(`{"stats":[{"name":"ioc.audit_journal_reachable","value":0}]}`), "binding"); journal {
		t.Fatal("unreachable journal qualified")
	}
	if _, journal := runtimeReadiness([]byte(`{"stats":[{"name":"ioc.audit_journal_reachable","value":1}]}`), "binding"); !journal {
		t.Fatal("successful journal delivery not recognized")
	}
	for _, key := range []string{"error_state", "errorState"} {
		rejected := map[string]interface{}{"http_filters": []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), goFilter("outbound"), router}}
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{
			"active_state": map[string]interface{}{"listener": map[string]interface{}{"http_filters": []interface{}{router}}},
			key:            map[string]interface{}{"failed_configuration": rejected}}}})
		if validFilterChains(raw, "binding") {
			t.Fatalf("rejected listener %s falsely qualified", key)
		}
	}
}

func TestQualificationResolvesActiveIstioTrafficExtensionWasm(t *testing.T) {
	name := "extensions.istio.io/trafficextension/team.binding-traceparent~istio-translated-wasmplugin"
	wasm := map[string]interface{}{"name": name, "config_discovery": map[string]interface{}{"type_urls": []interface{}{"type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm"}}}
	chain := func(direction string) map[string]interface{} {
		return map[string]interface{}{"http_filters": []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(),
			map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"local_workload_binding":` + fmt.Sprint(direction == "outbound") + `,"active_span_bridge":true,"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}},
			map[string]interface{}{"name": "envoy.filters.http.router"}}}
	}
	for _, tc := range []struct {
		name, filename string
		loaded, want   bool
	}{
		{"loaded", "/etc/sidecar/wasm/ioc_traceparent.wasm", true, true},
		{"not loaded", "/etc/sidecar/wasm/ioc_traceparent.wasm", false, false},
		{"wrong artifact", "/foreign.wasm", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configs := []interface{}{chain("inbound"), chain("outbound")}
			if tc.loaded {
				configs = append(configs, map[string]interface{}{"ecds_filters": []interface{}{map[string]interface{}{"ecds_filter": map[string]interface{}{"name": name, "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm", "config": map[string]interface{}{"configuration": map[string]interface{}{"value": `{"mode":"preserve"}`}, "vm_config": map[string]interface{}{"code": map[string]interface{}{"local": map[string]interface{}{"filename": tc.filename}}}}}}}}})
			}
			raw, _ := json.Marshal(map[string]interface{}{"configs": configs})
			if got := validFilterChains(raw, "binding"); got != tc.want {
				t.Fatalf("qualified=%v, want %v", got, tc.want)
			}
		})
	}
}

func bridgeTestFilter() map[string]interface{} {
	return activeSpanBridgePatch("SIDECAR_INBOUND")["patch"].(map[string]interface{})["value"].(map[string]interface{})
}

func TestFailureMetricHasOnlyFixedReasonLabels(t *testing.T) {
	r, _, _, _ := fixture(t)
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	// A status write may fail for this unpersisted fixture, but attempt metrics
	// must still contain no tenant or workload labels.
	before := &dto.Metric{}
	counter := failures.WithLabelValues("InvalidProfile")
	_ = counter.Write(before)
	_ = r.fail(context.Background(), b, "InvalidProfile")
	after := &dto.Metric{}
	_ = counter.Write(after)
	if after.GetCounter().GetValue() != before.GetCounter().GetValue()+1 || len(after.GetLabel()) != 1 || after.GetLabel()[0].GetName() != "reason" {
		t.Fatalf("invalid metric: %v", after)
	}
}

// Exercise the protected Secret path with real certificates and a real journal
// transport. Reconciliation still cannot qualify Pods without their admin probe.
func TestSecureJournalCredentialsMountRotateAndFailClosed(t *testing.T) {
	ctx := context.Background()
	r, c, dep, _ := fixture(t)
	r.Config.AllowInsecureDevelopment = false
	identity := "spiffe://test.example/agent"
	secret, serverCertificate := journalTestMaterial(t, identity, time.Now().Add(time.Hour))
	secret.Name, secret.Namespace = "journal-writer", "team"
	if err := c.Create(ctx, secret); err != nil {
		t.Fatal(err)
	}
	profile := &corev1.ConfigMap{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "operator", Name: "trusted"}, profile); err != nil {
		t.Fatal(err)
	}
	profile.Data["agent.sidecar-spec.yaml"] = strings.ReplaceAll(strings.ReplaceAll(spec, "allow_insecure_local: true", "source_uri_san: spiffe://test.example/source"), "activity_profile: boundary", "activity_profile: external")
	profile.Data["agent.journal-secret"] = secret.Name
	profile.Data["agent.journal-writer-uri-san"] = identity
	if err := c.Update(ctx, profile); err != nil {
		t.Fatal(err)
	}
	values := &corev1.ConfigMap{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "operator", Name: "runtime"}, values); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"CF_ENFORCEMENT_ALLOW_PLAINTEXT": "false", "BOUNDARY_ACTIVITY_ENABLED": "false",
		"AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "false", "AUDIT_JOURNAL_TLS_SERVER_NAME": "journal.test",
		"AUDIT_JOURNAL_WRITER_IDENTITIES": identity,
		"AUDIT_JOURNAL_TLS_CA_FILE":       "/etc/sidecar/journal/ca.crt",
		"AUDIT_JOURNAL_TLS_CERT_FILE":     "/etc/sidecar/journal/tls.crt",
		"AUDIT_JOURNAL_TLS_KEY_FILE":      "/etc/sidecar/journal/tls.key",
	} {
		values.Data[key] = value
	}
	if err := c.Update(ctx, values); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	originalHash := dep.Spec.Template.Annotations[hashAnnotation]
	if originalHash == "" {
		t.Fatal("valid secure prerequisites did not patch the workload")
	}
	var volumes map[string]corev1.VolumeSource
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[userVolume]), &volumes); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, volume := range volumes {
		if volume.Secret != nil && volume.Secret.SecretName == secret.Name {
			found = true
		}
	}
	if !found {
		t.Fatal("journal identity Secret is not mounted")
	}
	var mounts map[string]corev1.VolumeMount
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[userMount]), &mounts); err != nil {
		t.Fatal(err)
	}
	found = false
	for _, mount := range mounts {
		if mount.MountPath == "/etc/sidecar/journal" && mount.ReadOnly {
			found = true
		}
	}
	if !found {
		t.Fatal("journal credentials are not mounted read-only at validated paths")
	}
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	if condition(b, "Qualified") != "False" {
		t.Fatal("credential validation falsely qualified the workload without a Pod probe")
	}
	serialized, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(serialized), "PRIVATE KEY") || strings.Contains(fmt.Sprint(dep.Spec.Template.Annotations), "PRIVATE KEY") {
		t.Fatal("credential material escaped into metadata")
	}

	// Use exactly the accepted Secret material for a TLS 1.3 journal append.
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(secret.Data["ca.crt"]) {
		t.Fatal("test CA is invalid")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverCertificate}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert})), grpc.ChainUnaryInterceptor(auditmtls.AuditServiceInterceptor([]string{identity})))
	api.RegisterAuditServiceServer(server, secureJournalServer{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	dir := t.TempDir()
	for key, data := range secret.Data {
		if err := os.WriteFile(filepath.Join(dir, key), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	creds, err := auditmtls.ClientCredentials(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), "journal.test")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(creds))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rpcCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	response, err := api.NewAuditServiceClient(conn).AppendAuditRecord(rpcCtx, &api.AppendAuditRecordRequest{Record: &api.AuditRecord{AuditRecordId: "secure-final-record"}})
	if err != nil || response.GetAuditRecordId() != "secure-final-record" {
		t.Fatalf("secure append = %v, %v", response, err)
	}

	rotated, _ := journalTestMaterial(t, identity, time.Now().Add(time.Hour))
	secret.Data = rotated.Data
	if err := c.Update(ctx, secret); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Template.Annotations[hashAnnotation] == originalHash {
		t.Fatal("Secret rotation did not invalidate the workload hash")
	}
	before := dep.Spec.DeepCopy()
	values.Data["AUDIT_JOURNAL_TLS_KEY_FILE"] = "/wrong/path.key"
	if err := c.Update(ctx, values); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &dep.Spec) {
		t.Fatal("invalid credential mount path patched workload")
	}
	values.Data["AUDIT_JOURNAL_TLS_KEY_FILE"] = "/etc/sidecar/journal/tls.key"
	if err := c.Update(ctx, values); err != nil {
		t.Fatal(err)
	}
	secret.Data["tls.key"] = []byte("invalid")
	if err := c.Update(ctx, secret); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	if condition(b, "Qualified") != "False" || condition(b, "ProfileResolved") != "False" {
		t.Fatal("broken rotated credentials did not fail qualification closed")
	}
}

type secureJournalServer struct {
	api.UnimplementedAuditServiceServer
}

func (secureJournalServer) AppendAuditRecord(_ context.Context, request *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	return &api.AppendAuditRecordResponse{AuditRecordId: request.GetRecord().GetAuditRecordId()}, nil
}

func TestJournalSecretRejectsInvalidWriterMaterial(t *testing.T) {
	identity := "spiffe://test.example/agent"
	for _, tt := range []struct {
		name, configured, allowlist string
		expired, badTrust, badKey   bool
	}{
		{name: "wrong URI SAN", configured: "spiffe://test.example/other", allowlist: "spiffe://test.example/other"},
		{name: "unauthorized writer", configured: identity, allowlist: "spiffe://test.example/other"},
		{name: "expired", configured: identity, allowlist: identity, expired: true},
		{name: "untrusted chain", configured: identity, allowlist: identity, badTrust: true},
		{name: "mismatched key", configured: identity, allowlist: identity, badKey: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			expires := time.Now().Add(time.Hour)
			if tt.expired {
				expires = time.Now().Add(-time.Second)
			}
			secret, _ := journalTestMaterial(t, identity, expires)
			other, _ := journalTestMaterial(t, identity, time.Now().Add(time.Hour))
			if tt.badTrust {
				secret.Data["ca.crt"] = other.Data["ca.crt"]
			}
			if tt.badKey {
				secret.Data["tls.key"] = other.Data["tls.key"]
			}
			if err := validateJournalSecret(secret, tt.configured, tt.allowlist); err == nil {
				t.Fatal("invalid journal writer material was accepted")
			}
		})
	}
}

func journalTestMaterial(t *testing.T, identity string, notAfter time.Time) (*corev1.Secret, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(server bool) ([]byte, []byte) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		uri, err := url.Parse(identity)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{uri}}
		if server {
			cert.SerialNumber = big.NewInt(3)
			cert.DNSNames = []string{"journal.test"}
			cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, ca, key.Public(), caKey)
		if err != nil {
			t.Fatal(err)
		}
		keyDER, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	}
	cert, key := issue(false)
	serverCert, serverKey := issue(true)
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	return &corev1.Secret{Data: map[string][]byte{"ca.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), "tls.crt": cert, "tls.key": key}}, pair
}

func TestRuntimeReadinessRejectsConfiguredButUnloadedWasm(t *testing.T) {
	// The failed live ECDS dump contained the expected filename/mode without
	// error_state; it was indistinguishable from the recovered config dump.
	// Only the recovered VM exposed these runtime/plugin metrics. The injected
	// counter is defined after on_configure accepts preserve mode, even at zero.
	for _, tt := range []struct {
		name           string
		raw            string
		proxy, journal bool
	}{
		{name: "rejected ECDS with only journal stats", raw: `{"stats":[{"name":"ioc.audit_journal_reachable","value":0}]}`},
		{name: "no active VM", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":0},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0},{"name":"ioc.audit_journal_reachable","value":1}]}`, journal: true},
		{name: "foreign plugin VM", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.other-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0}]}`},
		{name: "configuration did not complete", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0}]}`},
		{name: "idle recovered preserve VM", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0},{"name":"ioc.audit_journal_reachable","value":0}]}`, proxy: true},
		{name: "VM and acknowledged journal", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0},{"name":"ioc.audit_journal_reachable","value":1}]}`, proxy: true, journal: true},
		{name: "malformed", raw: `invalid`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			proxy, journal := runtimeReadiness([]byte(tt.raw), "binding")
			if proxy != tt.proxy || journal != tt.journal {
				t.Fatalf("runtime readiness = (%v, %v); want (%v, %v)", proxy, journal, tt.proxy, tt.journal)
			}
		})
	}
}

func localOriginTestFilter() map[string]interface{} {
	return localOriginPatch("SIDECAR_OUTBOUND")["patch"].(map[string]interface{})["value"].(map[string]interface{})
}

func TestInboundRequiresFreshTLSCertificateValidation(t *testing.T) {
	resources := desiredResources("team", "binding", runtimeValues(), Config{Release: release()})
	found := false
	for _, resource := range resources {
		if resource.GetName() != "binding-inbound" {
			continue
		}
		patches, _, _ := unstructured.NestedSlice(resource.Object, "spec", "configPatches")
		for _, value := range patches {
			patch := value.(map[string]interface{})
			if patch["applyTo"] != "FILTER_CHAIN" {
				continue
			}
			context, _, _ := unstructured.NestedString(patch, "match", "context")
			tlsProtocol, _, _ := unstructured.NestedString(patch, "match", "listener", "filterChain", "transportProtocol")
			tls, _, _ := unstructured.NestedMap(patch, "patch", "value", "transport_socket", "typed_config")
			if context == "SIDECAR_INBOUND" && tlsProtocol == "tls" && tls["@type"] == "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext" && tls["disable_stateless_session_resumption"] == true && tls["disable_stateful_session_resumption"] == true {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("mediated inbound TLS allows resumption without fresh client certificate validation")
	}
}

func TestOutboundOnlyProfilePreservesOpaqueInboundTLS(t *testing.T) {
	for _, object := range desiredResources("team", "binding", runtimeValues(), Config{Release: release()}, false) {
		patches, _, _ := unstructured.NestedSlice(object.Object, "spec", "configPatches")
		for _, value := range patches {
			if value.(map[string]interface{})["applyTo"] == "FILTER_CHAIN" {
				t.Fatal("outbound-only profile changes inbound TLS")
			}
		}
	}
}
