<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# eBPF programs

Organized by feature, with each program's loader and boundary documented together.

| Feature | Kernel program | Userspace lifecycle |
|---|---|---|
| [MCP ingress guard](mcp_ingress/README.md) | `mcp_ingress/mcp_ingress.c`: scoped NOA backend packet filter | `mcp_ingress/loader.c` loads/attaches; `mcp_ingress/load.sh` installs before applications start |

Tests live in `tests/deployments/test_mcp_guard.py`; opt-in kernel qualification lives in
`scripts/integration/mcp_guard_e2e.py`. This is not a general host tracing or
mediation subsystem. No DaemonSet, host filesystem mount or process discovery is installed.
