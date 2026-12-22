// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

func MiddlewareTimeout(runtime map[string]string) string {
	return cmp.Or(runtime["OPENSHELL_MIDDLEWARE_TIMEOUT"], "3s")
}

func gatewayTimeout(runtime map[string]string) string {
	return cmp.Or(runtime["OPENSHELL_GATEWAY_TIMEOUT"], "4s")
}

// OpenShell accepts only integer milliseconds or seconds in the gateway TOML.
var gatewayDuration = regexp.MustCompile(`^[0-9]+(ms|s)$`)

func ValidateTimeouts(runtime map[string]string) error {
	cf, err := time.ParseDuration(cmp.Or(runtime["CF_ENFORCEMENT_TIMEOUT"], "2s"))
	if err != nil || cf <= 0 {
		return fmt.Errorf("CF_ENFORCEMENT_TIMEOUT must be positive")
	}
	middleware, err := time.ParseDuration(MiddlewareTimeout(runtime))
	if err != nil || middleware <= cf {
		return fmt.Errorf("OPENSHELL_MIDDLEWARE_TIMEOUT must exceed CF_ENFORCEMENT_TIMEOUT")
	}
	raw := gatewayTimeout(runtime)
	gateway, err := time.ParseDuration(raw)
	if err != nil || !gatewayDuration.MatchString(raw) || gateway < 10*time.Millisecond || gateway > 30*time.Second || gateway <= middleware {
		return fmt.Errorf("OPENSHELL_GATEWAY_TIMEOUT must be 10ms to 30s and exceed OPENSHELL_MIDDLEWARE_TIMEOUT")
	}
	return nil
}

func GatewayConfig(m Material, runtime map[string]string) (string, error) {
	if err := ValidateTimeouts(runtime); err != nil {
		return "", err
	}
	if runtime["OPENSHELL_CNI_QUALIFIED"] != "true" {
		return "", fmt.Errorf("OpenShell requires explicit supported CNI qualification")
	}
	for _, key := range []string{"OPENSHELL_GATEWAY_IMAGE", "OPENSHELL_SANDBOX_IMAGE", "OPENSHELL_SUPERVISOR_IMAGE", "OPENSHELL_CLIENT_IMAGE", "OPENSHELL_MIDDLEWARE_IMAGE"} {
		if !common.DigestImage.MatchString(runtime[key]) {
			return "", fmt.Errorf("OpenShell runtime image %s requires immutable digest", key)
		}
	}
	for _, key := range []string{"OPENSHELL_GATEWAY_SERVICE_ACCOUNT", "OPENSHELL_SANDBOX_SERVICE_ACCOUNT"} {
		if runtime[key] == "" || runtime[key] == "default" || len(validation.IsDNS1123Subdomain(runtime[key])) != 0 {
			return "", fmt.Errorf("OpenShell requires dedicated installation ServiceAccounts")
		}
	}
	payload := 65536
	if value := runtime["MAX_MEDIATED_BODY_BYTES"]; value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > openshellmiddleware.MaxPlatformBodyBytes {
			return "", fmt.Errorf("invalid OpenShell payload limit")
		}
		payload = n
	}
	q := strconv.Quote
	return fmt.Sprintf(`[openshell]
version = 2
[openshell.gateway]
name = %s
compute_driver = "kubernetes"
bind_address = "0.0.0.0:8080"
health_bind_address = "0.0.0.0:8081"
[openshell.gateway.auth]
allow_unauthenticated_users = false
[openshell.gateway.mtls_auth]
enabled = true
operator_enabled = false
[openshell.gateway.credential_storage]
key_encryption_key_env = "OPENSHELL_GATEWAY_CREDENTIAL_KEY_ENCRYPTION_KEY"
[openshell.gateway.tls]
cert_path = "/run/openshell-trust/gateway.crt"
key_path = "/run/openshell-trust/gateway.key"
client_ca_path = "/run/openshell-trust/ca.crt"
[openshell.gateway.gateway_jwt]
gateway_id = %s
signing_key_path = "/run/openshell-trust/signing.pem"
public_key_path = "/run/openshell-trust/public.pem"
kid_path = "/run/openshell-trust/kid"
ttl_secs = 3600
[[openshell.supervisor.middleware]]
name = "ioc-mediation"
grpc_endpoint = %s
tls_ca_cert_path = "/run/openshell-trust/ca.crt"
audience = %s
binding_policy = "exact"
bindings = ["http_request_pre_credentials", "http_response_pre_return"]
timeout = %s
max_payload_bytes = %d
[openshell.drivers.kubernetes]
workspace_mode = "shared"
namespace = %s
gateway_id = %s
service_account_name = %s
sandbox_runtime_image = %s
supervisor_image = %s
grpc_endpoint = %s
client_tls_secret_name = %s
allow_driver_config = false
`, q(m.Name), q(m.GatewayID), q("https://"+m.Name+"-middleware."+m.Namespace+".svc:15090"), q(m.Audience), q(gatewayTimeout(runtime)), payload, q(m.Namespace), q(m.GatewayID), q(runtime["OPENSHELL_SANDBOX_SERVICE_ACCOUNT"]), q(runtime["OPENSHELL_SANDBOX_IMAGE"]), q(runtime["OPENSHELL_SUPERVISOR_IMAGE"]), q("https://"+m.Name+"-gateway."+m.Namespace+".svc:8080"), q(m.Name+"-supervisor-ca")), nil
}
