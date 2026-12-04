# Decision Log

<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->

Export snapshot: **2026-12-04T08:38:38Z**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.
This is local exported work state, not live remote state or runtime verification.

## Records

| Decision | Status |
|---|---|
| [0001 — The proxy mediates L9 conversations and tool calling and applies a `Disposition`](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) | Accepted |
| [0002 — eBPF and Envoy filters are the black-box trace-propagation path to OXP](decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) | Superseded |
| [0003 — W3C `traceparent` propagation is in scope](decisions/0003-traceparent-propagation-in-scope.md) | Accepted |
| [0004 — The Cognition Engine is an out-of-process gRPC service](decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md) | Accepted |
| [0005 — The proxy is the Enforcement node of the IoC Cognition Fabric (L9 + OXP core)](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md) | Accepted |
| [0006 — Initial project structure mirrors the legacy layout as a README-first skeleton](decisions/0006-initial-project-structure.md) | Accepted |
| [0007 — Six deployment flavors, one `Disposition` contract](decisions/0007-deployment-flavors.md) | Accepted |
| [0008 — White-box and black-box operating models are both supported](decisions/0008-white-box-and-black-box-operating-models.md) | Accepted |
| [0009 — Traces are ingested through the CF Tracing contract, not sent to OXP](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) | Accepted |
| [0010 — SLIM is mediated by a terminating endpoint, not by network interception](decisions/0010-slim-mediation-endpoint-flavor.md) | Superseded |
| [0011 — The Enforcement submit is reference-only, blocking, and proto-first](decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) | Accepted |
| [0012 — The proxy only applies; it never decides locally](decisions/0012-the-proxy-only-applies-it-never-decides-locally.md) | Accepted |
| [0013 — `allow` and `block` first; `modify` and `inject` are deferred, not dropped](decisions/0013-allow-block-first-modify-and-inject-deferred.md) | Accepted |
| [0014 — The Enforcement contract is named for CF, not the Cognition Engine](decisions/0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) | Accepted |
| [0015 — CF orchestrates the Cognition Engine chain, not the proxy](decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) | Accepted |
| [0016 — December carries three flavors and the eBPF trace path](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) | Accepted |
| [0017 — The container supervisor mediates transparently only](decisions/0017-the-container-supervisor-mediates-transparently-only.md) | Accepted |
| [0018 — The proxy is a passive consumer of eBPF signal, and the eBPF trace path leaves December](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) | Accepted |
| [0019 — Agent-to-LLM HTTP(S) is outside the SLIM flavor's coverage boundary](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) | Superseded |
| [0020 — Fail-closed is the default posture when no `Disposition` arrives](decisions/0020-fail-closed-is-the-default-posture.md) | Accepted |
| [0021 — The mediation adapter is the only per-flavor component, and the SLIM one is the AgentBridge](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) | Accepted |
| [0022 — An optional containment layer beside the AgentBridge, with SHADI as its first implementation](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md) | Superseded |
| [0023 — The AgentBridge is the default flavor and December's lead deliverable](decisions/0023-the-agentbridge-is-the-default-flavor.md) | Accepted |
| [0024 — Tracing leaves December, and the audit record is the December evidence surface](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) | Accepted |
| [0025 — The AgentBridge mediates with SLIM alone, and containment stays optional](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) | Superseded |
| [0026 — The AgentBridge has two mediation modes: the relay ships in December, the Hosted AgentBridge comes after](decisions/0026-the-agentbridge-has-two-mediation-modes.md) | Superseded |
| [0027 — The AgentBridge runs natively in Rust](decisions/0027-the-agentbridge-runs-natively-in-rust.md) | Superseded |
| [0028 — Rust is the data-plane language; Go is the control plane and the BFF](decisions/0028-rust-is-the-data-plane-language.md) | Superseded |
| [0029 — The audit journal is an RPC to `ioc-mediation-core`, not a shared database](decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) | Accepted |
| [0030 — Go is the data-plane language; Rust is an Envoy-hosted extension](decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) | Accepted |
| [0031 — SLIM addressing travels as registered `extra` keys, not as typed fields](decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) | Accepted |
| [0032 — The reference demo is a purpose-built SLIM MAS mediated by the AgentBridge relay](decisions/0032-the-reference-demo-is-a-purpose-built-slim-mas.md) | Superseded |
| [0033 — Content availability and item identity before enforcement](decisions/0033-content-availability-and-item-identity-before-enforcement.md) | Superseded |
| [0034 — Demo profiles and permitted claims](decisions/0034-demo-profiles-and-permitted-claims.md) | Accepted |
| [0035 — Delivery sequencing around proven adapters](decisions/0035-proposed-delivery-sequencing.md) | Accepted |
| [0036 — CFN enforcement contract evolution](decisions/0036-cfn-enforcement-contract-v1.md) | Accepted |
| [0037 — Istio is the first automatic Kubernetes injection substrate](decisions/0037-istio-is-the-first-automatic-kubernetes-injection-substrate.md) | Accepted |
| [0038 — Black-box activity publication at the Envoy/Kubernetes boundary](decisions/0038-black-box-activity-publication-at-the-mediation-boundary.md) | Superseded |
| [0039 — The AgentBridge terminates MLS at the enforcement domain](decisions/0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md) | Superseded |
| [0040 — MAS-Lab is the validation venue, and NOA is the design-partner use case](decisions/0040-mas-lab-is-the-validation-venue.md) | Accepted |
| [0041 - SHADi sender verifier replaces the SLIM relay](decisions/0041-shadi-sender-verifier-replaces-slim-relay.md) | Superseded |
| [0042 - Observe correlation IDs travel as registered `extra` keys](decisions/0042-observe-correlation-ids-travel-as-registered-extra-keys.md) | Accepted |
| [0043 — Select audit persistence destinations through backend settings](decisions/0043-audit-persistence-destinations-and-backend-settings.md) | Accepted |
| [0044 — Automatically discover and continuously reconcile Envoy and SHADi deployments](decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md) | Accepted |
| [0045 — December releases Sidecar and OpenShell; AgentBridge runs on OpenShell and SHADi follows later](decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) | Accepted |
| [0046 - Include configured LLM HTTP routes in December Envoy/OpenShell coverage](decisions/0046-proposed-december-llm-http-coverage.md) | Proposed |
| [0047 — CFN-only audit without proxy persistence](decisions/0047-cfn-only-audit-without-proxy-persistence.md) | Accepted |
| [0048 — Envoy protected workloads deny network bypass](decisions/0048-envoy-protected-workloads-deny-network-bypass.md) | Accepted |
| [0049 — Native node guard and proxy instance startup fencing](decisions/0049-native-node-guard-and-proxy-startup-fencing.md) | Accepted |
| [0050 — Retire Envoy boundary activity publication](decisions/0050-retire-envoy-boundary-activity-publication.md) | Accepted |
| [0051 - Retire the SHADi flavor from OSS](decisions/0051-retire-shadi-flavor-for-oss.md) | Accepted |
| [0052 — Envoy A2A JSON response delivery authorization](decisions/0052-envoy-a2a-json-response-delivery.md) | Accepted |
| [0053 — Use SDK agent output for A2A response authorization](decisions/0053-sdk-agent-output-response-authorization.md) | Accepted |

## Pending Work

See [discussions](discussions.md); a proposed ADR is not an accepted contract. Amendment scopes remain in the individual ADRs.
