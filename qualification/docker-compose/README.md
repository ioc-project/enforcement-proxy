<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Docker Compose demos

For everyday setup use the [standalone Compose examples](../../demos/README.md)
with `ioc-proxy-cli up -f ioc.yaml`. The launchers and sibling CF checkout
described here belong to the qualification fixtures.

[NOA](noa/README.md) runs the published moderator, three specialists, native MCP
and Observe SDK with Envoy or OpenShell. The launcher overlays the configured sibling
CF/OXP deployment and enrolls its native context through the installed
[`ioc-proxy-cli` CLI](../../cli/README.md), which delegates to the public runtime.

The [Example MAS](example-mas/README.md) is an independent developer integration
example with two small agents, one MCP tool and genuine Observe SDK instrumentation.
It starts the full CFN/OXP/demo-ce stack, captures or adopts canonical IDs, and uses
the installed CLI without the NOA application or its bootstrap files.

```sh
# From the repository root after configuring the NOA and CF environments
python3 -m pip install -e ./cli
bash scripts/qualification/run-noa-docker.sh doctor envoy
bash scripts/qualification/run-noa-docker.sh up envoy
```

The backend generates all adapter routes, clusters, SidecarSpec, hosts and
credentials from original connections and canonical owner IDs. Explicit demo
onboarding creates and captures CFN IDs; existing MAS adoption requires the full
identity artifact. No static adapter setup or name-based identity resolution is
retained. Installation policy stays in the demo's protected `.env`.

Envoy covers outbound A2A/MCP/LLM and leaves UI-to-MAS direct.
OpenShell selects configured inspected HTTP/1.x A2A/MCP/model requests in native
sandboxes; browser ingress remains unmediated. See its
[profile guide](noa/openshell/README.md) for prerequisites and verification.
These profiles do not imply universal containment, receiver enforcement or MLS.

These demo launchers retain their native application runtimes; they are not
built-in integrations of the generic [setup CLI](../../cli/README.md).
Both infrastructures build each demo from its shared
[application directory](../../demos/README.md). The installed CLI checks
declared connections before proxy enrollment. After inputs have been prepared,
inspect that report with `ioc-proxy-cli --config qualification/docker-compose/<demo>/.local/ioc-proxy-cli/ioc.yaml compatibility`.
This does not replace the demo's live `verify` campaign.

See the [qualification overview](../README.md),
[NOA verification guide](noa/README.md#what-verify-proves).
