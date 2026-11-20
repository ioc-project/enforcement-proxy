// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package common

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

var (
	DigestImage = regexp.MustCompile(`^[^\s@]+@sha256:[a-f0-9]{64}$`)
	Digest      = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// DiagnosticError contains only operator-authored text and schema field names.
// Raw parser/validator errors must never be converted directly to this type.
type DiagnosticError string

func (e DiagnosticError) Error() string { return string(e) }

// Release is installed as one release-owned manifest, never environment-driven
// image selection per MAS. Qualification is release evidence, not a default.
type Release struct {
	NodeGuardImage     string `json:"nodeGuardImage"`
	NodeGuardPublicKey string `json:"nodeGuardPublicKey"`
	ID                 string `json:"id"`
	IstioVersion       string `json:"istioVersion"`
	EnvoyVersion       string `json:"envoyVersion"`
	ProxyImage         string `json:"proxyImage"`
	GoImage            string `json:"goImage"`
	WasmImage          string `json:"wasmImage"`
	WasmSHA256         string `json:"wasmSHA256"`
	ABIQualified       bool   `json:"abiQualified"`
}

func (r Release) Validate() error {

	if r.ID == "" || r.IstioVersion == "" || r.EnvoyVersion == "" || !r.ABIQualified {
		return DiagnosticError("release must contain explicit Istio/Envoy ABI qualification")
	}
	for _, image := range []string{r.ProxyImage, r.GoImage, r.WasmImage} {
		if !DigestImage.MatchString(image) {
			return DiagnosticError("release artifacts must use immutable sha256 digests")
		}
	}
	if !Digest.MatchString(r.WasmSHA256) {
		return DiagnosticError("release must contain the Wasm file checksum")
	}
	if err := nodeguard.ValidateConfig(r.NodeGuardImage, r.NodeGuardPublicKey); err != nil {
		return DiagnosticError("release requires immutable node guard artifact and public key")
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
		return DiagnosticError("operator namespace, runtime ConfigMap and existing Istio telemetry provider required")
	}
	return c.Release.Validate()
}

func ParseRelease(raw string) (Release, error) {
	var release Release
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&release); err != nil {
		var fieldType *json.UnmarshalTypeError
		if errors.As(err, &fieldType) {
			// Field comes from a decoder, so publish only known schema names.
			for _, field := range []string{"id", "istioVersion", "envoyVersion", "proxyImage", "goImage", "wasmImage", "wasmSHA256", "abiQualified", "nodeGuardImage", "nodeGuardPublicKey"} {
				if fieldType.Field == field {
					return Release{}, DiagnosticError("release bundle field " + field + " has an invalid type")
				}
			}
			return Release{}, DiagnosticError("release bundle must be a JSON object with correctly typed fields")
		}
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return Release{}, DiagnosticError("release bundle contains an unknown field")
		}
		return Release{}, DiagnosticError("release bundle must contain valid JSON")
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		return Release{}, DiagnosticError("release bundle must contain one JSON object")
	}
	if err := release.Validate(); err != nil {
		return Release{}, err
	}
	return release, nil
}

func ConfigurationHash(profile string, runtime map[string]string, release Release) string {
	raw, _ := json.Marshal(struct {
		Profile string
		Runtime map[string]string
		Release Release
	}{profile, runtime, release})
	return Hash(raw)
}
