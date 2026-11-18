# Proxy workflows

Follow one request through these diagrams while watching the
[operational logs](request-log.md#operational-console-logs). They describe the implemented
Envoy HTTP and SHADi sender adapters, sharing the Go mediation core and the published
[CFN enforcement contract](enforcement-contract.md). CFN selects the CE and owns evaluation;
the proxy submits references and applies the returned disposition. The third implemented adapter,
OpenShell, has its own [middleware request/response contract](openshell-middleware.md).

Deployment setup and updates are specified separately in [automatic adapter setup](adapter-setup.md):
the owner supplies IDs once at deployment and the controller propagates them without CFN discovery.
The shared controller generates Envoy/sidecar, SHADi or OpenShell configuration, scoped credentials and
workload settings on Docker/Compose and Kubernetes. Physical qualification and bounded runtime
gates control activation; live acceptance of rebuilt images remains separately tracked. These
diagrams describe per-request behavior. The [deployment guide](../../deployments/README.md)
owns setup; the [NOA guide](../../demos/docker-compose/noa/README.md) retains its dated demo
evidence. The generic [setup CLI](../../cli/README.md) wraps the installation paths; native demos
retain their application runtimes and scenario checks. The [specification index](README.md)
links the separate contracts.

## Envoy HTTP mediation

This diagram covers the external-reference profile on explicitly configured inbound/outbound
routes. The optional boundary-publication profile adds the stage described below. The filter holds the request
before the router can invoke its upstream. Headers and protocol metadata supply activity context;
MAS and agent identities come from the configured route and peer binding.
For the generated Docker configuration, the filter also checks the optional
[generation gate](enforcement-contract.md#envoy-sidecar-generation-gate) before evaluation and
before releasing a pending allow. Legacy configurations without gate fields retain their behavior.

```mermaid
sequenceDiagram
    autonumber
    participant caller as Caller
    participant envoy as Envoy Go filter
    participant core as Go mediation core
    participant cfn as CFN
    participant peer as Configured upstream
    participant audit as Volatile CFN audit queue

    caller->>envoy: HTTP request on a configured route
    envoy->>envoy: Hold request, select route and decision deadline
    envoy->>envoy: headers.received - inspect HTTP trace context
    envoy->>envoy: context.resolved - select HTTP, A2A or MCP activity
    envoy->>envoy: Validate peer binding and configured generation gate
    alt Invalid carrier, deadline, peer binding or activation
        envoy->>core: Reject locally without a CFN call
        core-->>envoy: Local validation rejection
        envoy-->>caller: HTTP 403
        envoy->>envoy: enforcement.applied - local_reply
    else Admitted request
        envoy->>core: Authorize MAS, source, destination and activity
        core->>core: enforcement.start - validate activity IDs
        core->>cfn: cfn.request - GetDisposition with payload and registered extra
        cfn-->>core: cfn.response or cfn.failed
        core->>core: enforcement.authorized - disposition or failure posture
        core-->>envoy: Permission result and provisional audit record
        alt Stream ended before application
            envoy->>envoy: enforcement.canceled - no terminal callback
        else Request can still be applied
            alt Permission allows release
                envoy->>envoy: Recheck peer, generation gate and cancellation
                alt Peer, activation and deadline still valid
                    envoy->>envoy: Continue request to router
                    envoy->>envoy: enforcement.applied - continue
                    envoy->>peer: Original HTTP request
                    peer-->>envoy: Upstream response or transport failure
                    envoy-->>caller: HTTP response or transport failure
                else Revalidation failed
                    envoy-->>caller: HTTP 403 - no upstream call
                    envoy->>envoy: enforcement.applied - local_reply
                end
            else BLOCK, unsupported action or CFN failure
                envoy-->>caller: Local HTTP rejection
                envoy->>envoy: enforcement.applied - local_reply
            end
        end
    end
    envoy->>audit: Enqueue final audit record at response or stream completion
    audit->>cfn: Asynchronous AppendAuditRecord on shared CF client
    cfn-->>audit: Matching committed receipt, or bounded retry/failure
```

An unconfigured route continues without this mediation workflow. For a configured route, local
activity-ID or registered-metadata validation may also reject inside the core before any CFN RPC.
One decision budget covers the hold, connection acquisition and CFN evaluation. It is not restarted
on retries. The original body is not included in `GetDisposition`.

### Activity context selection

| Configured mode | Selected activity | Log provenance |
|---|---|---|
| `http` | Original HTTP `traceparent`, including LLM routes; with no original carrier, an enabled trusted Istio bridge supplies active trace/span IDs | `http.traceparent` or `envoy.active_span` |
| `a2a_observe` | A2A REST `message.metadata.observe.traceparent` or JSON-RPC `params.metadata.observe.traceparent`; both must agree when present | The selected carrier path, or both paths |
| `mcp_observe` | `params._meta.traceparent`; control traffic may use existing HTTP context, while `tools/call` requires native context | `params._meta.traceparent` or `http.traceparent` |
| Legacy empty mode | Existing HTTP context; standalone legacy chains generate IDs when absent, while bridge-enabled chains use active IDs | `http.traceparent` or `envoy.active_span`; `headers.received` distinguishes `traceparent_generated` and `active_span_bridge` |

HTTP transport context and protected activity context can differ. Compare the initial
`http_trace_id`/`http_span_id` with the `trace_id`/`span_id` in `context.resolved` and `cfn.request`.
Optional Observe message, fork, session and event IDs travel as registered `extra` metadata.
Header logs describe selected context; they do not dump authorization, cookies, query strings or bodies.

### Istio transport context and optional boundary publication

Operator-managed Istio chains run preserve-mode Wasm, the native active-span header bridge,
Go and the router. The bridge overwrites the internal trace/span headers; Go consumes and
removes them even on unmatched routes. Existing HTTP carriers remain unchanged. If the carrier
is absent, the bridge supplies correlation IDs and the router later injects the full carrier;
Go does not invent sampling flags. Invalid original carriers are not repaired by this fallback.
Native A2A/MCP activity references retain their application-owned rules.

For `activity_profile: boundary`, the filter reserves bounded snapshot capacity, freezes the
complete supported JSON request and publishes a proposed-activity span before asking CF.
The CF request uses that new activity reference, not its transport parent. Message bytes still
stay outside `GetDisposition`.

```mermaid
sequenceDiagram
    participant filter as Envoy Go filter
    participant boundary as Boundary coordinator
    participant collector as OTLP Collector
    participant core as Go mediation core
    participant cfn as CFN

    filter->>filter: Hold and freeze complete supported JSON input
    filter->>boundary: Snapshot, configured identity and transport parent
    boundary->>collector: Publish completed proposed-activity SDK span
    alt Export accepted
        collector-->>boundary: Export acknowledgement
        boundary->>core: Mediate with published activity trace/span
        core->>cfn: GetDisposition with references and registered extra
        cfn-->>core: Disposition or CF failure
        core-->>boundary: Decision or configured failure posture
    else Export failed
        collector-->>boundary: Unavailable, deadline or invalid evidence
        boundary->>boundary: Record degraded outcome; no CF call
    end
    boundary-->>filter: Result and boundary evidence metadata
    filter->>filter: Recheck peer, snapshot headers and deadline before release
```

Collector acknowledgement alone does not establish CF/CE queryability or semantic completeness.
Export unavailability/deadline may use explicitly configured fail-open; invalid evidence does not.
Final peer/deadline checks still apply. Incomplete/oversized input, unsupported media/trailers,
capacity exhaustion and acquisition timeout reject before a CF call. These boundary admission
errors have their own HTTP statuses (`400`, `413`, `415`, `503`, `408`), so the external-profile
403 validation row below is not a universal boundary status.

Audit `boundary_evidence` records the producer/profile, export result/duration and transport parent.
For this profile compare `cfn.request` and the final audit activity IDs with the publication result;
`context.resolved` describes the preceding transport context. This path is Envoy-only and does not
implement the deferred CF tracing RPC. See the [activity contract](enforcement-contract.md#activity-span-reference-target)
and [transport correlation](tracing-contract.md#envoy-transport-correlation).

### Decision application and failure paths

| Condition | Envoy behavior | Log evidence |
|---|---|---|
| CFN ALLOW and final peer/deadline/generation checks pass | Release unchanged to the router | `returned_disposition=allow`, `operation=continue`, `applied_outcome=allowed` |
| CFN BLOCK | Local HTTP 403, no upstream call | `returned_disposition=block`, `operation=local_reply`, `applied_outcome=blocked` |
| MODIFY, INJECT or unknown action | Local HTTP 502, no upstream call | `applied_outcome=unsupported` |
| CFN unavailable or timed out, fail-closed | Local HTTP 403, no upstream call | `cfn.failed`, `applied_outcome=degraded`, fail-closed reason |
| CFN unavailable or timed out, explicitly configured fail-open | Release after final peer/deadline/generation checks | `operation=continue`, `applied_outcome=degraded`; this is not a CFN ALLOW |
| Other CFN RPC error | Local HTTP 503, no upstream call | RPC status and `applied_outcome=degraded` |
| Invalid local input, changed peer or failed configured generation gate | Local HTTP 403, no upstream call | `operation=local_reply`, `degradation_reason=local_validation` |
| Stream teardown wins before the terminal callback | No forwarding or local-reply callback | `enforcement.canceled`; a late CFN response is not logged as applied |

A decision deadline that is already expired during header admission is invalid input. If the
mediation context expires before CFN submission, the adapter rejects locally; if it expires after
CFN permission but before release, final revalidation prevents forwarding. Neither case is a
fail-open release. A CFN timeout can permit fail-open only while the adapter's enclosing budget
still permits its final checks.

Generation expiry, revocation or replacement also prevents release under either CF failure posture.
The filter preserves the returned disposition and decision-time IDs in the final audit record;
reconciliation cannot rewrite an in-flight request as a decision for a new identity.

`Continue` releases the request to Envoy's router. It does not establish upstream completion.
Only a confirmed upstream response marks invocation completed; router-local errors and teardown
retain the corresponding transport evidence. The final audit record is queued independently of
the console log. Queue acceptance and `enforcement.applied` do not acknowledge database persistence.

### Narration for the recording

1. **Receive and hold:** show `headers.received`, the configured route, MAS and agent identities,
   HTTP context and decision deadline. The upstream has not been invoked.
2. **Select the activity:** show `context.resolved`. Explain the carrier path and the exact activity
   trace/span pair, including any difference from HTTP transport context.
3. **Ask CFN:** show `enforcement.start` and the full `cfn.request`. Point to the five payload
   references and registered `extra`; CFN owns CE selection and evaluation.
4. **Receive the decision:** show `cfn.response` or `cfn.failed`, duration and
   `enforcement.authorized`. Separate BLOCK from an outage, timeout or unsupported action.
5. **Apply and record:** show `enforcement.applied` with operation and HTTP status, or
   `enforcement.canceled`. For a released request, explain that completion and the asynchronous
   CFN audit receipt are later evidence, not implied by ALLOW or `Continue`.

## SHADi sender authorization

The trusted sender host calls the Go verifier over mTLS before sending directly to the peer.
The verifier shares the CFN authorization path with Envoy. Its authorization response is not
evidence that the host applied the decision or that the peer executed the operation.

```mermaid
sequenceDiagram
    autonumber
    participant host as Trusted sender host
    participant verifier as Go SHADi verifier
    participant core as Go mediation core
    participant cfn as CFN
    participant peer as Destination host
    participant audit as Volatile CFN audit queue

    host->>verifier: mTLS POST /evaluate with activity and send references
    verifier->>verifier: Authenticate host and resolve configured source and destination
    verifier->>verifier: Validate request and bound authorization deadline
    alt Invalid host, request, route or deadline
        verifier-->>host: Deny without a CFN call
    else Admitted sender request
        verifier->>core: Authorize the protected activity
        core->>core: enforcement.start
        core->>cfn: cfn.request - reference-only GetDisposition
        cfn-->>core: cfn.response or cfn.failed
        core->>core: enforcement.authorized
        core-->>verifier: Permission result and authorization record
        verifier->>verifier: Recheck authorization deadline
        verifier->>audit: Enqueue authorization record, execution not yet observed
        verifier-->>host: Allow or deny with authorization record ID
        alt Explicit allow and host can still send
            host->>peer: Direct SLIM send
            peer-->>host: Response or transport error
        else Deny or authorization failure
            host->>host: Stop send, no peer invocation
        end
        opt Host reports linked application evidence
            host->>verifier: mTLS POST /observations with authorization record ID
            verifier->>verifier: Validate host, route and observation
            verifier->>audit: Enqueue separate linked observation
            verifier-->>host: HTTP 202 - accepted, not a persistence receipt
        end
    end
    audit->>cfn: Asynchronous AppendAuditRecord for each record
    cfn-->>audit: Matching committed receipt, or bounded retry/failure
```

SHADi requires fail-closed. CFN BLOCK returns a successful authorization RPC exchange with
`decision=deny`; authorization failures return a service error and never authorize a send.
The host's send trace/span pair remains separate from the protected activity pair submitted to CFN.
Linked observations can report application and transport results without creating a second CFN
decision. The sender host and destination host communicate directly; the Go verifier does not relay
the application payload and is not an external receiver authorization gate.

For this adapter, follow `enforcement.start`, `cfn.request`, `cfn.response` or `cfn.failed`, and
`enforcement.authorized`. `headers.received`, `context.resolved`, `enforcement.applied` and
`enforcement.canceled` are Envoy events. Use the linked audit observations for SHADi application
evidence. See the [SHADi contract](shadi-verifier.md) and [audit lifecycle](request-log.md).

## Implementation references

- [Envoy filter](../../backend/internal/adapters/envoy/filter.go) and [log events](../../backend/internal/adapters/envoy/logging.go).
- [Shared authorization and audit lifecycle](../../backend/internal/core/mediation/service.go).
- [CFN gRPC client](../../backend/pkg/cfenforcement/client.go).
- [SHADi authorization and observation handlers](../../backend/internal/adapters/shadi/handler.go).
- [Volatile CFN queue and delivery](../../backend/internal/auditdelivery).
