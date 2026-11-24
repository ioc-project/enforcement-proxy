<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Docker Compose demos

[NOA](noa/README.md) runs the published moderator, three specialists, native MCP
and Observe SDK with Envoy, SHADi or OpenShell. The launcher overlays the configured sibling
CF/OXP deployment and enrolls its native context through the
[public runtime](../../deployments/compose/enforcement-proxy-runtime/README.md).

The [Example MAS](example-mas/README.md) is an independent developer integration
example with two small agents, one MCP tool and genuine Observe SDK instrumentation.
It starts the full CFN/OXP/demo-ce stack, captures or adopts canonical IDs, and uses
the public runtime without the NOA application or its bootstrap files.

```sh
make demo name=noa adapter=envoy infra=docker
make demo name=noa adapter=shadi infra=docker
make demo name=noa adapter=openshell infra=docker
```

The backend generates all adapter routes, clusters, SidecarSpec, hosts and
credentials from original connections and canonical owner IDs. Explicit demo
onboarding creates and captures CFN IDs; existing MAS adoption requires the full
identity artifact. No static adapter setup or name-based identity resolution is
retained. Installation policy stays in the demo's protected `.env`.

Envoy covers outbound A2A/MCP/LLM and leaves UI-to-MAS direct. SHADi covers ingress
and A2A, plus experimental fork-backed native MCP `tools/call`; LLM stays direct.
OpenShell selects configured inspected HTTP/1.x A2A/MCP/model requests in native
sandboxes; browser ingress remains unmediated. See its
[profile guide](noa/openshell/README.md) for prerequisites and verification.
These profiles do not imply universal containment, receiver enforcement or MLS.

These demo launchers retain their native application runtimes; they are not
built-in integrations of the generic [setup CLI](../../cli/README.md).

See the [unified launcher](../README.md#single-entry-point),
[NOA verification guide](noa/README.md#what-verify-proves) and
[controlled sender integration](../../scripts/README.md#shadi-sender-e2e).
