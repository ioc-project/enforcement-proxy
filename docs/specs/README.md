# IoC Enforcement Proxy behavioral specifications

The [OpenShell middleware contract](openshell-middleware.md) pins the implementation on main to
official v0.1.6 and distinguishes authenticated business egress, telemetry and ungated ingress.

## Index

| Specification                                   | Owns                                                                                             |
| ----------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| [Traffic paths](traffic-paths.md)               | Supported visibility, routing and protocol boundaries                                            |
| [Proxy workflows](proxy-workflows.md)           | Mermaid sequences, activity selection, decision application and log narration for Envoy and SHADi |
| [Enforcement contract](enforcement-contract.md) | Published CF request/response, metadata registry and proposed extensions                         |
| [Enforcement rules](enforcement-rules.md)       | Apply, failure posture and transport lifecycle                                                   |
| [OpenShell middleware](openshell-middleware.md) | Pinned upstream authentication, native Docker/Kubernetes setup, HTTP mediation and qualification |
| [Request log](request-log.md)                   | Audit fields, capture/privacy, availability and loss semantics                                   |
| [CFN audit persistence](audit-persistence-settings.md) | Direct CF-owned append, shared CF transport, volatile queue/loss and adopted OpenShell audit variants |
| [Automatic adapter setup](adapter-setup.md) | Deployment-supplied IDs, Envoy/SHADi/OpenShell on Docker and Kubernetes, reconciliation and runtime qualification boundaries |
| [Helm adapter selection](helm-adapter-selection.md) | Identity controller, generated adapters, image preparation and deployment boundaries |
| [SHADi sender verifier](shadi-verifier.md)      | Sender-only adapter postponed from the December release (ADR 0045), mTLS identity binding, activity/send correlation and linked replies |
| [MasLab authorization adapter](maslab-integration.md) | Experimental cooperative HTTP/mTLS authorization endpoint; Python integration and deployment remain separate |
| [SLIM mediation](slim-mediation.md)             | Current sender scope, identity, correlation and retired relay history                            |
| [MCP mediation](mcp-mediation.md)               | Experimental tools-only sender, Envoy HTTP coverage and retired relay history                                  |
| [Tracing contract](tracing-contract.md)         | Deferred CF tracing RPC and its distinction from application/boundary OTLP publication |

The [generic setup CLI](../../cli/README.md) enrolls owner-supplied native Compose or Kubernetes
workloads using bundled resources and published images. It can also provision CF/SCOPE and manage
an optional CE. Image-based setup needs no source checkout; application runtimes and demo
verification remain with their owners, and the CLI has no built-in demo profiles. CLI/package
publication and live release qualification remain separate from implementation.

The [Docker deployment launcher](../../deployments/compose/enforcement-proxy-runtime/README.md)
captures the native Compose context and starts the shared controller. It consumes supplied
canonical IDs and connection settings, generates adapter/workload configuration and checks a
bounded activation lease. Kubernetes uses the same canonical identity model through protected
ConfigMaps. The [NOA demos](../../demos/docker-compose/noa/README.md) now use this setup workflow,
with independent native Docker and Kubernetes inputs. Named
[Docker](../../demos/docker-compose/noa/README.md) and
[Minikube](../../demos/mini-kube/noa/docs/validation.md) campaigns retain their dates and scope.
Only the transitions and onboarding cases explicitly recorded in those campaigns are qualified;
arbitrary-MAS compatibility and production release qualification remain separate.
[Documentation ownership](../README.md) separates implementation and named runtime evidence
from the complete ADR 0044 acceptance requirements.

## Fabric contracts

<a id="the-two-contracts"></a>

Enforcement is published by CF and consumed on main. Tracing is a deferred target whose historical draft PR #294 was closed without merge;
see the [tracing contract](tracing-contract.md) for its adoption status. Current traceparent propagation is not CF export. CFN audit-record ingestion
uses the published CF-owned contract and generated client. Earlier Envoy/SHADi delivery/readback
campaigns (`hck.3`) used the historical journal path; direct delivery has separate verification. OpenShell audit variants from CFN PR #78 are adopted; `hck.2` retains release qualification beyond the named native campaigns;
production CFN/CE and packaging qualification remain separate. See
[CFN audit persistence](audit-persistence-settings.md).

## Naming convention for contract namespaces

`ioc.cf.*` is fabric-owned, including audit ingestion. The proxy has no owned audit protobuf
or audit query/settings API. The proxy calls CF, not individual CEs. A Proposed ADR or future field in this documentation is not part of a shipped proto.
