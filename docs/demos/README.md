# Demos

Concrete demonstration scenarios — what is shown, in what order, with what said alongside it.

These are **source** documents, not generated views. A scenario's *shape* is settled in an ADR; this
directory holds the form that shape takes on the day. The two are kept apart deliberately: the
decision survives a change of date or venue, and the runbook does not.

Current runnable profiles use **Envoy or OpenShell**, including AgentBridge applications
on OpenShell. [ADR 0051](../decisions/0051-retire-shadi-flavor-for-oss.md) removes SHADi
and its native MCP/SLIM integration from OSS. `adapter=shadi` is rejected without fallback;
historical scenarios are not supported setup paths or future release commitments.

## Index

| Scenario | Date | State and provenance |
|---|---|---|
| [October SRE scenario](scenario_oct_20.md) | 2026-10-20 | Retired historical record with pinned sources; originally governed by [0032](../decisions/0032-the-reference-demo-is-a-purpose-built-slim-mas.md) and [0034](../decisions/0034-demo-profiles-and-permitted-claims.md), now amended/superseded by [0051](../decisions/0051-retire-shadi-flavor-for-oss.md) |

## The rule every scenario here inherits

[Demo claims](../decisions/0034-demo-profiles-and-permitted-claims.md) and the current
[coverage contract](../specs/traffic-paths.md) require a demo to name its **uncovered legs
in the narrative, not a footnote**. Containment is not CF enforcement and adds no mediation
coverage. The original rationale remains in historical ADRs 0022/0023; their retired
SHADi/SLIM scope is not a current commitment. Scenario records therefore carry a
*What must be said out loud* section and a *What this demo does not show* section. They are part of
the deliverable rather than presenter discretion, and a scenario without them is incomplete.

## Standalone applications

Use the [v2 onboarding guide](../../demos/README.md) for NOA and Example MAS.
From either application directory, `ioc-proxy-cli up -f ioc.yaml` starts
the managed Compose stack. Select external CF before the first run to use a
bound workspace. The Kubernetes profiles expect external CF.

## Executable harnesses

The harnesses use the installed CLI for shared setup operations and pre-enrollment
compatibility checks. Docker and Minikube consume one source tree per application
under [`demos/`](../../demos/README.md). Rendered manifests,
runtime prerequisites and dated live evidence retain their documented owners.

- [Example MAS Docker](../../qualification/docker-compose/example-mas/README.md) and
  [Minikube](../../qualification/mini-kube/example-mas/README.md): small A2A/MCP application
  with Envoy and OpenShell profiles, independent destination counters and
  CFN readback. Each directory owns its dated validation evidence.

- [NOA Minikube](../../qualification/mini-kube/noa/README.md): native Kubernetes MAS, demo-ce and platform with ADR0044 automatic Envoy or OpenShell setup, as amended by ADR 0051; see its validation guide for measured evidence.

- [NOA MAS](../../qualification/docker-compose/noa/README.md): upstream moderator and three
  specialists with the demo UI and native Observe OTLP. The UI calls the MAS directly.
  Envoy governs configured A2A/MCP/LLM routes emitted by the MAS through a controller-generated outbound
  gateway. See
  [current requirements and evidence](../../qualification/docker-compose/noa/README.md).

The December release moves AgentBridge enforcement to OpenShell (ADR 0045). Main includes
the [Docker NOA OpenShell harness](../../qualification/docker-compose/noa/openshell/README.md) and
the [native Minikube profile](../../qualification/mini-kube/noa/README.md), with
generated authenticated gateway setup, native HTTP A2A/MCP/model clients and explicit real
CF/OXP verification requirements. Both Docker adapters share the CF/SCOPE platform,
owner environment, canonical provisioning and controller state rather than per-adapter platform stacks. The
[LLM release amendment](../decisions/0046-proposed-december-llm-http-coverage.md) remains Proposed.
The qualification `python3 qualification/mini-kube/noa/runtime/run.py up` launcher supports
`up`, `attach`, `verify`, focused `mcp-verify` and `down`. Its complete six-role
owner artifact projects to five native sandboxes: moderator, three specialists and
MCP server. The `noa` caller remains routing-only ingress. The
[2026-11-13 public launcher campaign](../../qualification/mini-kube/noa/docs/validation.md)
passed 14 real CF/OXP cases twice and a subsequent `down` → `attach`/MCP check.
The earlier generic Kubernetes campaign remains separately recorded. These are local
results for their named revisions; production and release qualification remain separate.
The NOA Envoy profile uses authenticated HTTP routes; OpenShell uses authenticated
supervisor middleware for selected HTTP/1.x requests. Both cover configured A2A/MCP/model
HTTP paths within their documented visibility limits, not native SLIM transport. Their
local model-call evidence does not adopt the Proposed LLM release amendment.
See the [dated local-image CF/OXP qualification](../../qualification/mini-kube/noa/docs/validation.md)
for Compose and Minikube evidence and remaining limits. It is separate from unit
tests and does not establish production semantic CE qualification.

The Envoy/OpenShell profiles use CFN as the sole audit persistence destination. Their
verifiers independently read the run's records from CFN; there is no local debug
store, proxy UI/database or destination mode. The NOA application UI is separate. See the
[audit persistence spec](../specs/audit-persistence-settings.md#implementation-and-acceptance)
for receipt and loss semantics. The [dated native campaign results](../../qualification/mini-kube/noa/docs/validation.md)
retain the evidence for their historical topology, including independent `cfn_audit`
readback. Rafael accepted the Minikube Envoy timeout observations as local machine
performance limitations (`goak.24`); those runs do not qualify the later removal.
OpenShell uses the published
[CFN middleware extension](../specs/openshell-middleware.md#cfn-audit-compatibility)
for direct delivery. Its native opt-in verifier checks independent receiver counters,
actual OXP references, linked middleware records and exact persisted CFN readback.
The [2026-11-13 generic Kubernetes campaign](../../qualification/mini-kube/noa/docs/validation.md)
records native compatible-host execution; `hck.2` retains its remaining release
qualification scope. No local persistence fallback exists.

## Docker container names — 2026-12-03

Sequential Docker Desktop ARM64 Envoy rollouts of NOA and Example MAS verified
the exact declared container names after platform, CE and proxy enrollment:

| Demo | Containers matching the declared names | Functional request |
|---|---|---|
| NOA | 28/28 | HTTP 200 with a trip-planning answer |
| Example MAS | 23/23 | HTTP 200 with the expected normalized text |

Singleton application, adapter and CF/SCOPE containers used `ioc-*` names without
the `scale` segment or Compose's `-1` suffix. No manual container renaming was used.
The NOA platform and CE phases both retain the platform naming overlay. The CLI
also accepts explicit names for ephemeral initialization jobs; their names are
separate from retained CF dependency containers so retries do not collide.

The operator was compiled from the PR source and layered locally onto the published
Docker operator image; the other enforcement and CF components used published
images, and application wrappers were local builds. No images were published.
The campaigns used isolated Compose projects and fresh receipt directories,
ran one demo at a time, and retired their test containers and empty networks while
preserving volumes. Gorobo was not accessed and Lima was not started.
This qualifies Docker Envoy naming and a functional request, not the full adapter
matrix or Kubernetes behavior. Private local evidence is under
`.local/naming-final/`.

## Generic MAS setup

The [setup CLI](../../cli/README.md) configures owner-supplied MAS workloads and identities
with the native enforcement controllers. It ships no NOA or Example MAS profiles. The
[current demo entry points](../../demos/README.md) still own application deployment,
scenario-specific bootstrap and verification; their integration with the CLI is separate work.
