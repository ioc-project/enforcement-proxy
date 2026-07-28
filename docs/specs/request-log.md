# Spec — Request Log

Every intercepted in-scope request produces exactly one concise, auditable record. The log
is the evidence that a decision was made and, for a block, that the upstream was never
called.

## Record fields

| Field | Description |
|-------|-------------|
| Trace ID | From the W3C `traceparent` (preserved or created at ingress). Ties hops together. |
| Source | Where the request came from. |
| Destination | The intended upstream. |
| Protocol / route | The protocol or route classification of the call. |
| Outcome | `allowed` or `blocked`. |
| Block reason | Present when the outcome is `blocked`; the reason the call was denied. |

## Requirements

- One record per intercepted request.
- For a blocked request, the record must reflect that the upstream call did **not** happen.
- Records are queryable (per-pod via the sidecar admin API; cluster-wide via the operator
  aggregator).

See [decision 0003](../decisions/0003-traceparent-propagation-in-scope.md) for the trace-ID
source and [`enforcement-rules.md`](enforcement-rules.md) for how the outcome is produced.
