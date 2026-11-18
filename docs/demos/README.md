# Demos

Concrete demonstration scenarios — what is shown, in what order, with what said alongside it.

These are **source** documents, not generated views. A scenario's *shape* is settled in an ADR; this
directory holds the form that shape takes on the day. The two are kept apart deliberately: the
decision survives a change of date or venue, and the runbook does not.

## Index

| Scenario | Date | Shape settled by |
|---|---|---|
| [`scenario_oct_20.md`](scenario_oct_20.md) | 2026-10-20 | [decision 0032](../decisions/0032-the-reference-demo-is-a-purpose-built-slim-mas.md) and [0034](../decisions/0034-demo-profiles-and-permitted-claims.md) — scenario plus integration/semantic profiles |

## The rule every scenario here inherits

[Decision 0023](../decisions/0023-the-agentbridge-is-the-default-flavor.md) requires a demo to name
its **uncovered legs in the narrative, not a footnote**, and
[decision 0022](../decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md) forbids
letting *contained* be heard as *enforced*. Every document in this directory therefore carries a
*What must be said out loud* section and a *What this demo does not show* section. They are part of
the deliverable rather than presenter discretion, and a scenario without them is incomplete.

## Executable harnesses

- [Example MAS Docker](../../demos/docker-compose/example-mas/README.md) and
  [Minikube](../../demos/mini-kube/example-mas/README.md): small A2A/MCP application
  with Envoy, SHADi and OpenShell profiles, independent destination counters and
  CFN readback. Each directory owns its dated validation evidence.

- [NOA Minikube](../../demos/mini-kube/noa/README.md): native Kubernetes MAS, demo-ce and platform with ADR0044 automatic Envoy, SHADi or OpenShell setup; see its validation guide for measured evidence.

- [NOA MAS](../../demos/docker-compose/noa/README.md): upstream moderator and three
  specialists with the demo UI and native Observe OTLP. The UI calls the MAS directly.
  Envoy governs configured A2A/MCP/LLM routes emitted by the MAS through a controller-generated outbound
  gateway. The former SHADi proposal fixture is retired from the NOA demo. See
  [current requirements and evidence](../../demos/docker-compose/noa/README.md).

The December release moves AgentBridge enforcement to OpenShell (ADR 0045). Main includes
the [Docker NOA OpenShell harness](../../demos/docker-compose/noa/openshell/README.md) and
the [native Minikube profile](../../demos/mini-kube/noa/README.md), with
generated authenticated gateway setup, native HTTP A2A/MCP/model clients and explicit real
CF/OXP verification requirements. The three Docker flavors now share one running backend,
owner environment, canonical provisioning and controller state rather than per-flavor CF/audit stacks. The
[LLM release amendment](../decisions/0046-proposed-december-llm-http-coverage.md) remains Proposed;
SHADi harnesses remain for its later release.
The public `make demo name=noa adapter=openshell infra=mini-kube` launcher supports
`up`, `attach`, `verify`, focused `mcp-verify` and `down`. Its complete six-role
owner artifact projects to five native sandboxes: moderator, three specialists and
MCP server. The `noa` caller remains routing-only ingress. The
[2026-11-13 public launcher campaign](../../demos/mini-kube/noa/docs/validation.md)
passed 14 real CF/OXP cases twice and a subsequent `down` → `attach`/MCP check.
The earlier generic Kubernetes campaign remains separately recorded. These are local
results for their named revisions; production and release qualification remain separate.
The SHADi profile's governed A2A paths use direct trusted SHADi hosts and sender authorization;
The NOA Envoy profile uses authenticated HTTP routes. Both deliver audit records directly to CFN through bounded volatile queues.
The native MCP relay is retired. The NOA SHADi profile separately authorizes experimental
native MCP `tools/call` through its fork-backed sender host; LLM stays direct.
The NOA Envoy profile covers configured MCP/LLM HTTP routes.
See the [current local-image CF/OXP qualification](../../demos/mini-kube/noa/docs/validation.md)
for Compose and Minikube evidence and remaining limits. It is separate from unit
tests and does not establish production semantic CE qualification.

The Envoy/SHADi profiles use CFN as the sole audit persistence destination. Their
verifiers independently read the run's records from CFN; there is no local debug
store or destination mode. See the
[audit persistence spec](../specs/audit-persistence-settings.md#implementation-and-acceptance)
for receipt and loss semantics. The [dated native campaign results](../../demos/mini-kube/noa/docs/validation.md)
retain the evidence for their historical topology, including independent `cfn_audit`
readback. Rafael accepted the Minikube Envoy timeout observations as local machine
performance limitations (`goak.24`); those runs do not qualify the later removal.
OpenShell uses the published
[CFN middleware extension](../specs/openshell-middleware.md#cfn-audit-compatibility)
for direct delivery. Its native opt-in verifier checks independent receiver counters,
actual OXP references, linked middleware records and exact persisted CFN readback.
The [2026-11-13 generic Kubernetes campaign](../../demos/mini-kube/noa/docs/validation.md)
records native compatible-host execution; `hck.2` retains its remaining release
qualification scope. No local persistence fallback exists.

## Generic MAS setup

The [setup CLI](../../cli/README.md) configures owner-supplied MAS workloads and identities
with the native enforcement controllers. It ships no NOA or Example MAS profiles. The
[current demo entry points](../../demos/README.md) still own application deployment,
scenario-specific bootstrap and verification; their integration with the CLI is separate work.
