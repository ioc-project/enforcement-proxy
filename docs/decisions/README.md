# Decisions (ADRs)

<!-- kind: generated · source: numbered ADRs; generator: scripts/docs/generate_docs.py -->

ADRs own decisions, not live work status. Accepted does not mean implemented or verified.
Proposed records do not supersede accepted decisions. Read the record for exact amendment scope.
Correct factual errors in place with a date; use a new ADR for a changed decision. Keep old IDs.
Regenerate this index with `python3 scripts/docs/generate_docs.py`.

## Current reading path

Start with [0051](0051-retire-shadi-flavor-for-oss.md): Envoy and OpenShell are the two
supported adapters. SHADi, its native MCP/SLIM integration and proxy-owned mappings are
retired, not postponed. Removed selections fail explicitly; CF-owned schemas/history remain.
[0050](0050-retire-envoy-boundary-activity-publication.md) independently retires Envoy
boundary activity publication and rejects its old route profile. 0051 only amends its
retention of SHADi, not that Envoy decision.
Read 0012/0015 for ownership, 0021/0030 for shared components/language as amended by 0051,
0047 for CFN-only audit without a proxy database/UI, 0031/0042 for metadata narrowed by 0051,
and 0034 for demo claims. 0036 supersedes 0033; 0024 still defers tracing.
0045 retains December Sidecar/OpenShell delivery, including AgentBridge on OpenShell;
0051 supersedes its SHADi postponement. 0046's LLM coverage amendment remains Proposed.
0039/0041 preserve historical relay/sender-host rationale; 0027/0028 are historical too.
0040 fixes the KPI venue. Read the charter for current KPI/coverage scope, and each ADR
for its exact amendment or supersession boundary.

## Index

| Decision | Status |
|---|---|
| [0001 — The proxy mediates L9 conversations and tool calling and applies a `Disposition`](0001-mediation-and-disposition-at-the-mas-boundary.md) | Accepted |
| [0002 — eBPF and Envoy filters are the black-box trace-propagation path to OXP](0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) | Superseded |
| [0003 — W3C `traceparent` propagation is in scope](0003-traceparent-propagation-in-scope.md) | Accepted |
| [0004 — The Cognition Engine is an out-of-process gRPC service](0004-cognition-engine-is-an-out-of-process-grpc-service.md) | Accepted |
| [0005 — The proxy is the Enforcement node of the IoC Cognition Fabric (L9 + OXP core)](0005-enforcement-node-of-the-ioc-cognition-fabric.md) | Accepted |
| [0006 — Initial project structure mirrors the legacy layout as a README-first skeleton](0006-initial-project-structure.md) | Accepted |
| [0007 — Six deployment flavors, one `Disposition` contract](0007-deployment-flavors.md) | Accepted |
| [0008 — White-box and black-box operating models are both supported](0008-white-box-and-black-box-operating-models.md) | Accepted |
| [0009 — Traces are ingested through the CF Tracing contract, not sent to OXP](0009-traces-are-ingested-through-the-cf-tracing-contract.md) | Accepted |
| [0010 — SLIM is mediated by a terminating endpoint, not by network interception](0010-slim-mediation-endpoint-flavor.md) | Superseded |
| [0011 — The Enforcement submit is reference-only, blocking, and proto-first](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) | Accepted |
| [0012 — The proxy only applies; it never decides locally](0012-the-proxy-only-applies-it-never-decides-locally.md) | Accepted |
| [0013 — `allow` and `block` first; `modify` and `inject` are deferred, not dropped](0013-allow-block-first-modify-and-inject-deferred.md) | Accepted |
| [0014 — The Enforcement contract is named for CF, not the Cognition Engine](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) | Accepted |
| [0015 — CF orchestrates the Cognition Engine chain, not the proxy](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) | Accepted |
| [0016 — December carries three flavors and the eBPF trace path](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) | Accepted |
| [0017 — The container supervisor mediates transparently only](0017-the-container-supervisor-mediates-transparently-only.md) | Accepted |
| [0018 — The proxy is a passive consumer of eBPF signal, and the eBPF trace path leaves December](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) | Accepted |
| [0019 — Agent-to-LLM HTTP(S) is outside the SLIM flavor's coverage boundary](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) | Superseded |
| [0020 — Fail-closed is the default posture when no `Disposition` arrives](0020-fail-closed-is-the-default-posture.md) | Accepted |
| [0021 — The mediation adapter is the only per-flavor component, and the SLIM one is the AgentBridge](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) | Accepted |
| [0022 — An optional containment layer beside the AgentBridge, with SHADI as its first implementation](0022-an-optional-containment-layer-beside-the-agentbridge.md) | Superseded |
| [0023 — The AgentBridge is the default flavor and December's lead deliverable](0023-the-agentbridge-is-the-default-flavor.md) | Accepted |
| [0024 — Tracing leaves December, and the audit record is the December evidence surface](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) | Accepted |
| [0025 — The AgentBridge mediates with SLIM alone, and containment stays optional](0025-the-agentbridge-mediates-with-slim-alone.md) | Superseded |
| [0026 — The AgentBridge has two mediation modes: the relay ships in December, the Hosted AgentBridge comes after](0026-the-agentbridge-has-two-mediation-modes.md) | Superseded |
| [0027 — The AgentBridge runs natively in Rust](0027-the-agentbridge-runs-natively-in-rust.md) | Superseded |
| [0028 — Rust is the data-plane language; Go is the control plane and the BFF](0028-rust-is-the-data-plane-language.md) | Superseded |
| [0029 — The audit journal is an RPC to `ioc-mediation-core`, not a shared database](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) | Accepted |
| [0030 — Go is the data-plane language; Rust is an Envoy-hosted extension](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) | Accepted |
| [0031 — SLIM addressing travels as registered `extra` keys, not as typed fields](0031-slim-addressing-travels-as-registered-extra-keys.md) | Accepted |
| [0032 — The reference demo is a purpose-built SLIM MAS mediated by the AgentBridge relay](0032-the-reference-demo-is-a-purpose-built-slim-mas.md) | Superseded |
| [0033 — Content availability and item identity before enforcement](0033-content-availability-and-item-identity-before-enforcement.md) | Superseded |
| [0034 — Demo profiles and permitted claims](0034-demo-profiles-and-permitted-claims.md) | Accepted |
| [0035 — Delivery sequencing around proven adapters](0035-proposed-delivery-sequencing.md) | Accepted |
| [0036 — CFN enforcement contract evolution](0036-cfn-enforcement-contract-v1.md) | Accepted |
| [0037 — Istio is the first automatic Kubernetes injection substrate](0037-istio-is-the-first-automatic-kubernetes-injection-substrate.md) | Accepted |
| [0038 — Black-box activity publication at the Envoy/Kubernetes boundary](0038-black-box-activity-publication-at-the-mediation-boundary.md) | Superseded |
| [0039 — The AgentBridge terminates MLS at the enforcement domain](0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md) | Superseded |
| [0040 — MAS-Lab is the validation venue, and NOA is the design-partner use case](0040-mas-lab-is-the-validation-venue.md) | Accepted |
| [0041 - SHADi sender verifier replaces the SLIM relay](0041-shadi-sender-verifier-replaces-slim-relay.md) | Superseded |
| [0042 - Observe correlation IDs travel as registered `extra` keys](0042-observe-correlation-ids-travel-as-registered-extra-keys.md) | Accepted |
| [0043 — Select audit persistence destinations through backend settings](0043-audit-persistence-destinations-and-backend-settings.md) | Accepted |
| [0044 — Automatically discover and continuously reconcile Envoy and SHADi deployments](0044-automatic-adapter-discovery-and-continuous-reconciliation.md) | Accepted |
| [0045 — December releases Sidecar and OpenShell; AgentBridge runs on OpenShell and SHADi follows later](0045-december-releases-sidecar-and-openshell-shadi-follows.md) | Accepted |
| [0046 - Include configured LLM HTTP routes in December Envoy/OpenShell coverage](0046-proposed-december-llm-http-coverage.md) | Proposed |
| [0047 — CFN-only audit without proxy persistence](0047-cfn-only-audit-without-proxy-persistence.md) | Accepted |
| [0048 — Envoy protected workloads deny network bypass](0048-envoy-protected-workloads-deny-network-bypass.md) | Accepted |
| [0049 — Native node guard and proxy instance startup fencing](0049-native-node-guard-and-proxy-startup-fencing.md) | Accepted |
| [0050 — Retire Envoy boundary activity publication](0050-retire-envoy-boundary-activity-publication.md) | Accepted |
| [0051 - Retire the SHADi flavor from OSS](0051-retire-shadi-flavor-for-oss.md) | Accepted |
| [0052 — Envoy A2A JSON response delivery authorization](0052-envoy-a2a-json-response-delivery.md) | Accepted |
| [0053 — Use SDK agent output for A2A response authorization](0053-sdk-agent-output-response-authorization.md) | Accepted |

## Superseded

| Historical decision | Status |
|---|---|
| [0002 — eBPF and Envoy filters are the black-box trace-propagation path to OXP](0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) | Superseded |
| [0010 — SLIM is mediated by a terminating endpoint, not by network interception](0010-slim-mediation-endpoint-flavor.md) | Superseded |
| [0019 — Agent-to-LLM HTTP(S) is outside the SLIM flavor's coverage boundary](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) | Superseded |
| [0022 — An optional containment layer beside the AgentBridge, with SHADI as its first implementation](0022-an-optional-containment-layer-beside-the-agentbridge.md) | Superseded |
| [0025 — The AgentBridge mediates with SLIM alone, and containment stays optional](0025-the-agentbridge-mediates-with-slim-alone.md) | Superseded |
| [0026 — The AgentBridge has two mediation modes: the relay ships in December, the Hosted AgentBridge comes after](0026-the-agentbridge-has-two-mediation-modes.md) | Superseded |
| [0027 — The AgentBridge runs natively in Rust](0027-the-agentbridge-runs-natively-in-rust.md) | Superseded |
| [0028 — Rust is the data-plane language; Go is the control plane and the BFF](0028-rust-is-the-data-plane-language.md) | Superseded |
| [0032 — The reference demo is a purpose-built SLIM MAS mediated by the AgentBridge relay](0032-the-reference-demo-is-a-purpose-built-slim-mas.md) | Superseded |
| [0033 — Content availability and item identity before enforcement](0033-content-availability-and-item-identity-before-enforcement.md) | Superseded |
| [0038 — Black-box activity publication at the Envoy/Kubernetes boundary](0038-black-box-activity-publication-at-the-mediation-boundary.md) | Superseded |
| [0039 — The AgentBridge terminates MLS at the enforcement domain](0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md) | Superseded |
| [0041 - SHADi sender verifier replaces the SLIM relay](0041-shadi-sender-verifier-replaces-slim-relay.md) | Superseded |
