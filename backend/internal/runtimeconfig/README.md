<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Shared runtime configuration

`ConnectionFromEnv` loads the CF connection, audit queue capacity and audit RPC timeout. Use it when a component does not capture mediated bodies or publish boundary activities. It requires `CF_ENFORCEMENT_ADDRESS` and delegates CF connection validation to the existing CF configuration loader. Audit delivery defaults to a queue capacity of 256 and an RPC timeout of 2 seconds.

`FromEnv` also loads capture limits, redaction patterns, failure posture and boundary activity configuration. It continues to require `MAX_MEDIATED_BODY_BYTES`, `AUDIT_CAPTURE_MAX_BYTES` and `AUDIT_REDACT_PATTERNS`. Connection-only loading does not relax these requirements for existing callers.

Run the package regressions from `backend` with `go test ./internal/runtimeconfig/...`.
