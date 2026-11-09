// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package operator reconciles canonical deployment identities into supported adapters.
// It owns neither the CF policy plane nor the controller's audit database.
package operator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	ownerLabel          = "ioc.cisco.com/binding"
	hashAnnotation      = "ioc.cisco.com/configuration-hash"
	finalizer           = "ioc.cisco.com/mediation-protection"
	ownershipAnnotation = "ioc.cisco.com/owned-template-fields"
)

var (
	BindingGVK  = schema.GroupVersionKind{Group: "ioc.cisco.com", Version: "v1alpha1", Kind: "MediationBinding"}
	digestImage = regexp.MustCompile(`^[^\s@]+@sha256:[a-f0-9]{64}$`)
	digest      = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// diagnosticError contains only operator-authored text and schema field names.
// Raw parser/validator errors must never be converted directly to this type.
type diagnosticError string

func (e diagnosticError) Error() string { return string(e) }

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
		return diagnosticError("release must contain explicit Istio/Envoy ABI qualification")
	}
	for _, image := range []string{r.ProxyImage, r.GoImage, r.WasmImage} {
		if !digestImage.MatchString(image) {
			return diagnosticError("release artifacts must use immutable sha256 digests")
		}
	}
	if !digest.MatchString(r.WasmSHA256) {
		return diagnosticError("release must contain the Wasm file checksum")
	}
	return nil
}

type Config struct {
	ProfileSHA256                                  string
	RuntimeActivation                              *runtimegate.KubernetesConfig
	Installation                                   string
	WorkloadNamespaces                             []string
	Namespace, RuntimeConfigMap, TelemetryProvider string
	ReleaseBundleConfigMap                         string
	Release                                        Release
	AllowInsecureDevelopment                       bool
}

func (c Config) Validate() error {
	if c.Namespace == "" || c.RuntimeConfigMap == "" || c.TelemetryProvider == "" {
		return diagnosticError("operator namespace, runtime ConfigMap and existing Istio telemetry provider required")
	}
	return c.Release.Validate()
}

func parseRelease(raw string) (Release, error) {
	var release Release
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&release); err != nil {
		var fieldType *json.UnmarshalTypeError
		if errors.As(err, &fieldType) {
			// Field comes from a decoder, so publish only known schema names.
			for _, field := range []string{"id", "istioVersion", "envoyVersion", "proxyImage", "goImage", "wasmImage", "wasmSHA256", "abiQualified"} {
				if fieldType.Field == field {
					return Release{}, diagnosticError("release bundle field " + field + " has an invalid type")
				}
			}
			return Release{}, diagnosticError("release bundle must be a JSON object with correctly typed fields")
		}
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return Release{}, diagnosticError("release bundle contains an unknown field")
		}
		return Release{}, diagnosticError("release bundle must contain valid JSON")
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		return Release{}, diagnosticError("release bundle must contain one JSON object")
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
