// Package operator adopts CASA workloads into the existing Istio data plane.
// It owns neither the CF policy plane nor the controller's audit database.
package operator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	ProfileAnnotation   = "ioc.cisco.com/mediation-profile"
	DeAdoptAnnotation   = "ioc.cisco.com/de-adopt"
	ownerLabel          = "ioc.cisco.com/binding"
	hashAnnotation      = "ioc.cisco.com/configuration-hash"
	finalizer           = "ioc.cisco.com/mediation-protection"
	ownershipAnnotation = "ioc.cisco.com/owned-template-fields"
)

var (
	MASGVK      = schema.GroupVersionKind{Group: "casa.io", Version: "v1alpha1", Kind: "MultiAgentSystem"}
	BindingGVK  = schema.GroupVersionKind{Group: "ioc.cisco.com", Version: "v1alpha1", Kind: "MediationBinding"}
	digestImage = regexp.MustCompile(`^[^\s@]+@sha256:[a-f0-9]{64}$`)
	digest      = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Release is installed as one release-owned manifest, never environment-driven
// image selection per MAS. Qualification is release evidence, not a default.
type Release struct {
	ID           string `json:"id"`
	IstioVersion string `json:"istioVersion"`
	EnvoyVersion string `json:"envoyVersion"`
	ProxyImage   string `json:"proxyImage"`
	GoImage      string `json:"goImage"`
	WasmImage    string `json:"wasmImage"`
	WasmSHA256   string `json:"wasmSHA256"`
	ABIQualified bool   `json:"abiQualified"`
}

func (r Release) Validate() error {
	if r.ID == "" || r.IstioVersion == "" || r.EnvoyVersion == "" || !r.ABIQualified {
		return fmt.Errorf("release must contain explicit Istio/Envoy ABI qualification")
	}
	for _, image := range []string{r.ProxyImage, r.GoImage, r.WasmImage} {
		if !digestImage.MatchString(image) {
			return fmt.Errorf("release artifacts must use immutable sha256 digests")
		}
	}
	if !digest.MatchString(r.WasmSHA256) {
		return fmt.Errorf("release must contain the Wasm file checksum")
	}
	return nil
}

type Config struct {
	Namespace, RuntimeConfigMap, TelemetryProvider string
	ReleaseBundleConfigMap                         string
	Release                                        Release
	AllowInsecureDevelopment                       bool
}

func (c Config) Validate() error {
	if c.Namespace == "" || c.RuntimeConfigMap == "" || c.TelemetryProvider == "" {
		return fmt.Errorf("operator namespace, runtime ConfigMap and existing Istio telemetry provider required")
	}
	return c.Release.Validate()
}

func parseRelease(raw string) (Release, error) {
	var release Release
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&release); err != nil {
		return Release{}, fmt.Errorf("invalid release bundle: %w", err)
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		return Release{}, fmt.Errorf("release bundle must contain one JSON object")
	}
	if err := release.Validate(); err != nil {
		return Release{}, err
	}
	return release, nil
}
func Object(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	o.SetNamespace(namespace)
	o.SetName(name)
	return o
}
func BindingName(mas, workload string) string {
	return "ioc-" + hash([]byte(mas + "/" + workload))[:24]
}
func hash(raw []byte) string { s := sha256.Sum256(raw); return hex.EncodeToString(s[:]) }
func configurationHash(profile string, runtime map[string]string, release Release, secretVersion string) string {
	raw, _ := json.Marshal(struct {
		Profile       string
		Runtime       map[string]string
		Release       Release
		SecretVersion string
	}{profile, runtime, release, secretVersion})
	return hash(raw)
}
func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func condition(b *unstructured.Unstructured, kind string) string {
	conditions, _, _ := unstructured.NestedSlice(b.Object, "status", "conditions")
	for _, value := range conditions {
		m, ok := value.(map[string]interface{})
		if ok && m["type"] == kind {
			return fmt.Sprint(m["status"])
		}
	}
	return ""
}
func safeName(value string) bool {
	return len(value) > 0 && len(value) <= 253 && !strings.ContainsAny(value, "/\\ \t\r\n")
}
