// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditmtls

import (
	"fmt"
	"strconv"
	"strings"
)

// ServerConfig configures the controller's private journal listener.
type ServerConfig struct {
	CAFile                  string
	CertFile                string
	KeyFile                 string
	AllowedWriterIdentities []string
	AllowInsecureLocal      bool
}

func ServerConfigFromEnv(getenv func(string) string) (ServerConfig, error) {
	allowInsecureLocal, err := strconv.ParseBool(defaultValue(getenv("BFF_GRPC_ALLOW_INSECURE_LOCAL"), "false"))
	if err != nil {
		return ServerConfig{}, fmt.Errorf("audit mTLS: invalid BFF_GRPC_ALLOW_INSECURE_LOCAL")
	}
	config := ServerConfig{
		CAFile:                  strings.TrimSpace(getenv("BFF_GRPC_TLS_CA_FILE")),
		CertFile:                strings.TrimSpace(getenv("BFF_GRPC_TLS_CERT_FILE")),
		KeyFile:                 strings.TrimSpace(getenv("BFF_GRPC_TLS_KEY_FILE")),
		AllowedWriterIdentities: splitIdentities(getenv("BFF_GRPC_AUDIT_WRITER_IDENTITIES")),
		AllowInsecureLocal:      allowInsecureLocal,
	}
	if allowInsecureLocal {
		return config, nil
	}
	if config.CAFile == "" || config.CertFile == "" || config.KeyFile == "" {
		return ServerConfig{}, fmt.Errorf("audit mTLS: BFF_GRPC_TLS_CA_FILE, BFF_GRPC_TLS_CERT_FILE, and BFF_GRPC_TLS_KEY_FILE are required")
	}
	if len(config.AllowedWriterIdentities) == 0 {
		return ServerConfig{}, fmt.Errorf("audit mTLS: BFF_GRPC_AUDIT_WRITER_IDENTITIES is required")
	}
	return config, nil
}

func splitIdentities(raw string) []string {
	var identities []string
	for _, identity := range strings.Split(raw, ",") {
		if identity = strings.TrimSpace(identity); identity != "" {
			identities = append(identities, identity)
		}
	}
	return identities
}

func defaultValue(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// ClientConfig is an enforcement runtime's workload identity and trust material for
// the controller's private audit journal.
type ClientConfig struct {
	CAFile     string
	CertFile   string
	KeyFile    string
	ServerName string
}
