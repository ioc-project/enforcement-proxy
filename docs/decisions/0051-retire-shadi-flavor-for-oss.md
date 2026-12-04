# 0051 - Retire the SHADi flavor from OSS

**Status:** Accepted - 2026-12-03, by explicit repository-owner instruction.
**Supersedes:** [0041](0041-shadi-sender-verifier-replaces-slim-relay.md)'s SHADi sender
adapter and retained native MCP/SLIM implementation; the SHADi/SLIM-specific implementation
commitments in [0010](0010-slim-mediation-endpoint-flavor.md),
[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md),
[0022](0022-an-optional-containment-layer-beside-the-agentbridge.md),
[0025](0025-the-agentbridge-mediates-with-slim-alone.md),
[0026](0026-the-agentbridge-has-two-mediation-modes.md),
[0032](0032-the-reference-demo-is-a-purpose-built-slim-mas.md) and
[0039](0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md).
**Amends:** [0007](0007-deployment-flavors.md),
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md),
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md),
[0023](0023-the-agentbridge-is-the-default-flavor.md),
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md),
[0031](0031-slim-addressing-travels-as-registered-extra-keys.md),
[0034](0034-demo-profiles-and-permitted-claims.md),
[0035](0035-proposed-delivery-sequencing.md),
[0040](0040-mas-lab-is-the-validation-venue.md),
[0042](0042-observe-correlation-ids-travel-as-registered-extra-keys.md),
[0044](0044-automatic-adapter-discovery-and-continuous-reconciliation.md),
[0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md),
[0047](0047-cfn-only-audit-without-proxy-persistence.md),
[0048](0048-envoy-protected-workloads-deny-network-bypass.md),
[0049](0049-native-node-guard-and-proxy-startup-fencing.md) and
[0050](0050-retire-envoy-boundary-activity-publication.md), only where they retain
SHADi/SLIM as a supported or postponed proxy flavor, mapping, setup or qualification path.
ADR 0050's Envoy boundary-publication retirement remains in force; this amendment only
replaces its statement retaining SHADi's existing contract.
The LLM coverage proposal in [0046](0046-proposed-december-llm-http-coverage.md) remains
Proposed; this retirement does not accept it.
**Tracking:** `ioc-scaling-enforcement-proxy-1wba`.

## Context

The owner selected removal, not continued postponement, of the SHADi flavor for OSS.
Keeping its hosts, verifier, transport forks, build/deployment recipes and setup options
would retain a third supported surface after that decision. Earlier integration campaigns
and ADR rationale remain useful historical evidence, not current support claims.

## Decision

1. Support exactly two implemented adapters: Envoy and OpenShell. Preserve their shared
   Go mediation core, reference-only CF client, allow/block behavior, identity binding,
   failure posture and direct best-effort CFN audit delivery. AgentBridge applications
   on OpenShell remain valid; AgentBridge is not a synonym for the removed flavor.
2. Remove the SHADi verifier, trusted hosts/identity tooling, native MCP/SLIM host,
   adapter-only Rust workspaces/dependencies, controller integration, deployment/demo
   examples and setup options. Keep the independent Envoy Wasm extension.
3. Reject `shadi` explicitly at every adapter-selection boundary. Do not alias it to
   Envoy/OpenShell, silently use a default, or preserve a third experimental flavor.
   Existing installations must be deliberately retired and re-enrolled using a supported
   adapter after its prerequisites are met; no automatic migration is claimed.
4. Remove proxy-owned `AuthorizationContext`/`ResponseObservation` sender types and
   their mapping, `ioc.slim.*` registry entries, `ioc.transport=slim` and
   `ioc.adapter=shadi_verifier` support. Keep OpenShell's distinct middleware audit
   variants and HTTP/Observe metadata. Removed metadata must fail validation.
5. Do not change CF-owned published protobufs, generated packages, stored audit history
   or compatibility promises. CF owns any later schema cleanup. The OSS proxy has no
   audit UI, database, BFF or local query API (0047 remains in force).

## History and qualification

Keep every historical ADR ID and rationale, with retirement notices where applicable.
Remove current SHADi/SLIM/MCP sender specifications; their last pre-retirement versions are
[SHADi](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/shadi-verifier.md),
[SLIM](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md)
and [native MCP](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/mcp-mediation.md).
These pinned sources are historical, not install instructions for this checkout.

Old evidence retains its date, revision and limits. Removal does not requalify Envoy,
OpenShell, native node protection or production CF/CE operation. Current acceptance
must check both supported adapters, explicit rejection of removed selections/metadata,
documentation links and the absence of a retained SHADi deployment path. Generated Beads
views and the ADR index are regenerated by the task owner, not hand-edited.

## Historical removal validation, 2026-12-03 (before 59399cce integration)

**Historical pre-integration evidence, not merged-branch qualification.** These results were recorded
before rebasing onto `59399cce` (PR #437). They do not qualify the merged branch after
Envoy boundary publication was removed by ADR 0050. Retain the original run scope and
artifacts below; the separate post-integration section records fresh checks and remaining gaps.

Local qualification used this retirement branch, based on `caec868f`, and images built
from its source. CF/SCOPE used the retained Cognition Fabric installation at `5304927`;
its data was preserved. Evidence is local under ignored `integration-results/`, not
an assertion that CI runs the real provider or a production certification.

| Check | Result and boundary |
|---|---|
| Shared backend | Full Go race suite, including both retained adapters, controllers, audit codec and delivery, passed |
| Source/package checks | Go vet, 850-test Python regression run (four opt-in skips), 15 unchanged Beads integration tests, 91 CLI tests, resource integrity checks, strict portal and Docs/Beads checks passed; scoped integration cleanup has separate focused tests |
| Native Envoy | Real Go-filter/Wasm path passed allow/block, upstream failures and CF outage against a controlled published-contract fixture |
| Docker controller | Public enrollment, stable reconciliation, restart recovery, identity/environment updates and scoped retirement passed |
| Native OpenShell | Real v0.1.6 supervisor/gateway passed A2A/MCP/LLM allow/block, concurrent correlation, CF/middleware outages, recovery and retirement with controlled receivers |
| NOA with real CF/SCOPE | Envoy public `action=verify` passed the full journey, MCP/LLM content decisions, dependency outages/recovery and CFN persisted audit readback |
| NOA on OpenShell | Real-provider journey, ten configured routes with linked responses, concurrent A2A, and direct A2A/MCP content allow/block checks passed |
| Flavor switching | OpenShell and Envoy reused the same MAS and CF/SCOPE data; the demo was left running on Envoy |
| Linux network guard | Real network-namespace/CNI fixtures passed Envoy isolation, admin spoofing, IPC permissions and startup fencing |

The Envoy model-driven A2A content-denial case was explicitly skipped because the
moderator declined to forward the sensitive text. This is not proof of that CE rule;
the direct OpenShell A2A denial and controlled Envoy denial are separate evidence.
An independent real-provider receipt for denied OpenShell LLM calls was not available,
so the full public OpenShell verifier was not claimed as passed. Its LLM denial and
outage cases used controlled receivers. No fresh live Kubernetes campaign was run;
operator, chart and Linux-kernel tests do not replace cluster qualification.

An additional simultaneous two-MAS MCP run reached Docker subnet exhaustion from
empty networks left by disposable qualification runs. Cleanup now removes only empty
networks carrying the exact test-project ownership label. After capacity was restored,
concurrent Docker inspection still exceeded its deadline with the full NOA stack running.
This stress run is not qualified; no runtime deadline or fail-closed check was weakened.

Representative local evidence: `retire-shadi-20261203/envoy-composed/evidence.json`,
`openshell/evidence.json`, `canonical-controller/evidence.json`,
`retire-shadi-20261203/noa-openshell-real/evidence.json`,
`noa/noa-clean-139cf2b6-228e-4e2d-8661-bc918f927f71/evidence.json`,
`noa/noa-enforcement-514d85b5-3bba-4baa-aa79-1ab71fa5f1b6/evidence.json`,
`noa/noa-sdk-events-d97b4431-2984-42f6-95dd-def38d371c7b/evidence.json` and
`noa-cfn-audit-fdc6998c10a7467495cb8b1d47bedb4f/evidence.json`.

## Post-59399cce validation, 2026-12-03

The parent task recorded the following fresh results after integrating `59399cce`
(PR #437), using rebuilt native adapter images. These results are separate from the
historical pre-integration evidence above. Controlled protocol fixtures do not establish
real CF/CE behavior, production acceptance or live Kubernetes qualification.

| Check | Post-integration result and boundary |
|---|---|
| Shared backend | Full Go race suite passed; lint and build passed |
| CLI | 90 passed, one real-Docker test intentionally skipped in the offline test scope |
| JavaScript | Six tests passed |
| Focused regression | 77 Minikube-related tests passed; fixture suite: 58 tests, 57 passed and one skipped; 14 additional parent-focused tests passed. These are test-suite results, not a fresh live Minikube campaign |
| Documentation | Docs/Beads consistency, generated-view freshness, documentation tests and strict portal build passed |
| Native OpenShell | Full controlled live campaign passed: A2A/MCP/LLM allow/block, concurrency, outages/recovery, controller restart and retirement |
| Native Envoy Go/Wasm | Seven cases and seven audit records, zero drops; passed after the activation-lease test fixture fix described below |
| Two-MAS MCP stress | Failed during second enrollment with Docker network-namespace inspection timeouts, including with the NOA controller paused; not qualified |
| Real-CF NOA positive flow | Post-merge UI to moderator to three specialists to MCP/LLM passed on fresh current images, with 327 spans |
| Real-CF NOA full verification | Public `action=verify` passed: sensitive A2A delegation blocked before specialist execution, neutral delegation allowed, CFN/SCOPE outages failed closed and recovered, native MCP/LLM allow/block checks passed, and persisted CFN audit readback passed |

The Envoy composition fixture now uses `DockerActivationLease` on a native Docker
volume. The previous host-file gate open raced Docker Desktop's view of atomic file
replacement, producing an outbound 403. The fresh native-volume run passed; this is
a test-fixture correction, not a relaxed runtime deadline or fail-closed gate.

The two-MAS MCP rerun still failed with the NOA controller paused. That result does
not establish a resource-only cause or a pre-existing baseline failure. Durable follow-up
`ioc-scaling-enforcement-proxy-y4md` tracks this failed qualification. Scoped cleanup
of owned test networks succeeded. The NOA controller was then resumed; public `up`
reported `Active` with the new images, and `/healthz` on port 18090 reported ready.
The subsequent full real-CF verification passed as recorded above. Unlike the historical
pre-integration run, the model-driven sensitive A2A delegation case executed and passed;
it was not skipped. The earlier OpenShell provider-receipt and live Kubernetes limits
still apply.

Post-integration artifacts:

- Native Envoy: `integration-results/retire-shadi-20261203/after-main/envoy-composed/evidence.json`.
- Native OpenShell: `integration-results/openshell/evidence.json`.
- Failed two-MAS MCP stress: `integration-results/retire-shadi-20261203/after-main/canonical-mcp/evidence.json`.
- Real-CF NOA journey: `integration-results/noa/noa-clean-d95a525f-8819-4380-9215-a9360ff205e7/evidence.json`.
- Real-CF A2A decisions/outages: `integration-results/noa/noa-enforcement-9341de3c-2874-42c6-aec8-c1dc77890ebe/evidence.json`.
- Real-CF MCP/LLM decisions: `integration-results/noa/noa-sdk-events-9c003181-bd3c-424b-af58-f83715495cdb/evidence.json`.
- CFN persisted audit: `integration-results/noa-cfn-audit-fe17d61f49f5495d8cd7e035f91836a6/evidence.json`.
