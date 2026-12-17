<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Native OpenShell v2 verification

The [one-file guide](../../../cli/README.md#openshell-with-one-yaml) covers
the installation inputs. The following results are from a scoped live run on
2026-12-16 with temporary test drivers. The standard `make integration-openshell`
campaign uses a controlled CF protocol receiver. It does not run this live test.

## Scope and reproduction

Use isolated test installations and a test CF account. The live campaign used
the CF management service, CFN, PostgreSQL and Demo CE from the
[local CF fixture](../python_cf_live/run.py), with development transport and
identity rules. The application receivers counted requests and returned
synthetic responses. Each decision below invoked the CE and matched the
proxy authorization by MAS, source, destination, trace and span.

1. On Docker Desktop, use the [pinned gateway](gateway.py) and
   [application fixture](campaign.py) with three native services. Supply the
   gateway's trust paths, ID, middleware settings and local images via the
   [Compose example](../../../cli/examples/openshell-compose.yaml). Register
   the caller, peer, MCP server and model with the CLI. Repeat registration
   and check the identity receipt. Allow caller to peer and tools, then deny
   caller to model. Point enforcement at the real CFN. Use the CLI for
   enrollment and retirement instead of the fixture's direct launcher.
2. On a disposable Minikube profile, use Kubernetes 1.35.1 with containerd,
   Calico and Agent Sandbox v0.1.1. Verify Strict supplemental groups and
   [test ingress and egress](../../../qualification/mini-kube/example-mas/scripts/openshell_runtime.py)
   before acknowledging the prerequisites. Use the
   [Kubernetes example](../../../cli/examples/openshell-kubernetes.yaml) with
   three stateless HTTP Deployments and matching Services. Stage each with
   zero replicas and the explicit `ioc.cisco.com/openshell-replicas: "1"`
   annotation. Supply existing CF IDs and the caller's `A2A_HTTP_URLS`.
   Allow the first peer and deny the second.
3. After `up`, check the active binding. Send a fresh trace and span for each
   request. Compare CF audit with the receiver counter before and after the
   request. Repeat `up` and compare sandbox IDs. Run `down` and verify cleanup.

## Results

| Environment | Request | HTTP | Receiver delta | Trace |
| --- | --- | ---: | ---: | --- |
| Compose | A2A allowed | 200 | 1 | `903fccaeb4a1465aa5cf1f221ae162fa` |
| Compose | MCP allowed | 200 | 1 | `76d84d9f0305445bab88207edb6a5257` |
| Compose | Model blocked | 403 | 0 | `673a4894b3134f7fb30486049faa2cdb` |
| Kubernetes | A2A allowed | 200 | 1 | `4af1c785286b4079a0900ca9b70bb540` |
| Kubernetes | A2A blocked | 403 | 0 | `5ab81fad9baa487baa9f05cc84704b18` |

Repeating `up` preserved all three sandboxes in each environment. Docker
retirement left the test gateway inventory empty. Kubernetes reached
`Retired` and removed the Sandbox resources while preserving the UIDs of
the three Deployments and three Services. The Kubernetes gateway restarted
twice before the middleware became reachable, then recovered without manual
intervention. The Docker trial exposed an incompatible CF deadline, which
the CLI now rejects before registration.

These checks cover the native adapter and identity policies on this test
platform. They do not establish production isolation, real provider
behavior, or per-call identity switching inside a shared sandbox.
