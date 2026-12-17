# 0052 — Envoy A2A JSON response delivery authorization

**Status:** Accepted for the opt-in NOA Compose and Minikube profiles — 2026-11-27, by Rafael Silva's instruction to implement request and response blocking while keeping CFN and Demo CE code, contracts and images unchanged.
**Amends:** [0038](0038-black-box-activity-publication-at-the-mediation-boundary.md)'s experimental publisher scope to include a held A2A response delivery.
**Tracking:** `y8z0`. Broader model/tool response work (`goak.17`) and production publisher qualification (`s36`) remain separate.

## Amendment — SDK-owned output, 2026-11-27

[ADR 0053](0053-sdk-agent-output-response-authorization.md) supersedes the response publication mechanism below. ADR 0053's December contract update also supersedes the reversed identity pair. The original qualification below records the historical unchanged-CE implementation.

## Decision

Use the existing `GetDisposition` RPC a second time, after collecting a complete JSON
response and before releasing response headers or body. Reverse the configured source
and destination identities, keep the request trace/session and create a fresh activity
span. Request event/message IDs cannot identify this new activity. The response has its
own bounded hold budget and always fails closed, including when requests use fail-open.

The proposed operation is `ioc.a2a.deliver_response`. Publish its input as an OTLP
`tool.started` log through the existing Collector/SCOPE exporter, alongside a completed
proposed-activity span. The existing Demo CE `a2a_message_input` selector evaluates the
held JSON from that exact activity. Do not introduce a new action class, CF payload,
CE endpoint or direct proxy-to-CE call. Proxy producer/scope attributes describe origin;
they do not establish authenticated publisher provenance or remote-agent execution.

NOA JSON adds specialist-to-moderator permission and content rules. The unchanged CE
does not distinguish a response phase: these rules apply to that identity pair. Envoy
only invokes this path for the response of an already admitted configured A2A stream;
it does not expose a new reverse request route.

Keep two linked authorization audit records using the existing CFN schema. The original
request retains the actual specialist invocation/completion. The response record describes
delivery: BLOCK has `not_called`, ALLOW has `attempted` (not confirmed consumption).
Its boundary evidence links the request audit ID/span and observed request completion.
Setting BLOCK plus `completed` on one record violates the existing CFN validator.

## Supported profile and evidence

This first profile accepts bounded, uncompressed JSON objects, including HTTP bodies
split across frames. It rejects SSE, compression, declared/observed trailers, malformed
or duplicate-key JSON, oversized bodies and expired holds. Streaming authorization is
deferred. Receive-budget expiry is enforced at the next encode callback; finite native
Envoy timeouts terminate stalled peers because the Go ABI cannot send a reply while
waiting for data. Publication, CF failure, activation revocation and stream cancellation cannot
release held content. Audit delivery retains the existing asynchronous volatile-queue limits.

The [NOA guide](../../qualification/docker-compose/noa/README.md)
owns reproduction and measured Compose evidence; the [native validation guide](../../qualification/mini-kube/noa/docs/validation.md)
records the separate Minikube campaign. Tests with a controlled upstream
qualify transport behavior separately from real NOA agent execution. This decision
does not promote the experimental publisher to a production profile or qualify other
adapters, model/tool responses, arbitrary Kubernetes deployments or untested Envoy builds.

### Informational-header correction — 2026-11-27

The native Envoy Go bridge's `encode1xxHeaders` does not call the Go response gate.
Review reproduced an upstream HTTP 103 containing secret headers reaching the client
when the HTTP connection manager (HCM) had `proxy_100_continue=true`. The qualified
profile therefore requires upstream informational responses to be suppressed natively:
generated standalone and Istio HCM configurations explicitly set
`proxy_100_continue=false`, and response-enabled native qualification rejects
incompatible observed settings. Request-only native profiles retain their previous
informational-header behavior. The operator reads the actual admitted proxy Pod's
literal `A2A_RESPONSE_ENABLED`; the nodeguard supervisor uses the environment it
passes to its governed Envoy child after verifying the profile's generation binding.
An invalid or unresolved runtime setting fails qualification. The absent HCM field is accepted in an admin dump because Envoy omits its false default.

An Istio protobuf MERGE of this scalar false cannot reliably clear an inherited true.
Istio 1.30.2 enables forwarding by default through
[`ENABLE_100_CONTINUE_HEADERS`](https://github.com/istio/istio/blob/1.30.2/pilot/pkg/features/experimental.go).
The demo-owned NOA Istiod revision sets this environment variable to `false`, so
listeners are generated safely at their source. Existing control planes outside the
NOA demo must likewise disable forwarding in the configuration source before enabling
response authorization; the operator
does not change a shared mesh's Istiod settings. The active-dump check is required
before activation and refuses remaining true values; the false MERGE patch alone
does not establish protection. Standalone qualification uses the generated bootstrap,
immutable artifact checks, protected mounts and exact startup configuration. Both
paths retain the existing trusted configuration-writer boundary and lease renewal
checks. No Envoy fork or change to CFN/Demo CE is required.

The durable controlled regression is
[`scripts/integration/noa_response_barrier.py`](../../scripts/integration/noa_response_barrier.py),
using the [response barrier fixture](../../backend/tests/fixtures/responsebarrier/main.go).
With compatible plugin/runtime images already built and ABI-qualified, run:

```sh
make integration-response SIDECAR_IMAGE="$SIDECAR_IMAGE" ENVOY_RUNTIME_IMAGE="$ENVOY_RUNTIME_IMAGE"
```

**Qualification update, 2026-12-09.** The target builds the Linux fixture for the
runtime image architecture. The CI Envoy suite uses the same plugin and runtime images
as its composition test. A direct request to the fixture checks that the raw-socket
detector sees HTTP 103. Mediated calls check that the client socket stays silent
while the response decision is pending.

On 2026-11-27, the current real Envoy binary passed all nine safe cases: ALLOW,
BLOCK, decision timeout, ALLOW/BLOCK with upstream 103, and four concurrent calls.
The unsafe control exposed 88 bytes of HTTP 103 headers before the decision, as
expected. Local evidence is under `integration-results/noa/` in
`noa-response-barrier-649fa3ca08/evidence.json` and
`noa-response-barrier-5d42c844e2/evidence.json`. These runs use a controlled
CF/Collector/upstream and a test-only activation lease; they do not qualify live
CFN/SCOPE publication, production controller leases or native Minikube response
enforcement. Separate live Minikube qualification passed the four response cases
at both physical hops, the complete NOA campaign and CFN/SCOPE outage/recovery.
The final operator/node-guard repeat retained six qualified bindings and 140
governed HCMs with informational forwarding disabled. See the native validation
guide for exact evidence, unchanged CF images and platform prerequisites.
