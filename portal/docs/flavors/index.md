<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Compare flavors

A flavor is a way of putting the shared mediation core in the traffic path. Under
[ADR 0021](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)
the adapter is the only per-flavor component: the CF client, decision logic, failure
posture machinery, capture policy and audit delivery are shared. Supported postures and
traffic coverage still depend on the adapter.

| | [Sidecar](sidecar.md) | [OpenShell](openshell.md) |
|---|---|---|
| **Interception point** | Envoy `envoy.filters.http.golang` filter before the router | OpenShell supervisor egress middleware (`HTTP_REQUEST/PRE_CREDENTIALS`) |
| **Runtime** | Kubernetes with Istio native profile; Docker Compose for development | NVIDIA OpenShell v0.1.6 sandboxes on Docker or Kubernetes (Agent Sandbox) |
| **Traffic** | Configured, visible HTTP routes: A2A, MCP and model calls | Selected HTTP/1.x A2A sends, MCP `tools/call` and model requests |
| **Caller identity** | Downstream certificate URI SAN, or a protected per-Pod binding | Gateway-signed extension JWT bound to the sandbox ID |
| **Destination identity** | Envoy's resolved upstream cluster | Exact method, scheme, host, port and path selector |
| **Denial** | Envoy local `403` | OpenShell's platform-owned request denial |
| **Install** | Helm chart (controller) or the Compose runtime; `adapter=envoy` | Helm `openshell.enabled` or the Compose runtime; `adapter=openshell` |
| **Status** | December release scope | December release scope; experimental adapter |
| **Not covered** | Opaque TLS, unmatched routes, unmediated ingress | HTTP/2/3, gRPC/SLIM, WebSocket frames, `tls: skip`, opaque TLS, browser ingress |

## Which one should I use?

- Use the **Sidecar** when your agents already run as Kubernetes workloads behind Istio
  and talk plain HTTP to each other, to MCP servers and to model gateways.
- Use **OpenShell** when agents run, or should run, in sandboxes whose egress the
  runtime already owns, including AgentBridge agents speaking A2A or MCP over HTTP/1.x.

Both need the same CF/CFN endpoint and canonical identities, so a MAS can switch flavors
without changing its MAS, member or MCP IDs. The
[NOA qualification harness](../quickstart/noa.md#qualify-an-adapter) exercises both;
the CF introductory sample uses Envoy.

## Other adapters

| Adapter | State |
|---|---|
| Cilium, in-process SDK | Deferred targets with no implementation |
| eBPF | Not a mediation adapter; the NOA demo uses a scoped MCP ingress packet guard |
