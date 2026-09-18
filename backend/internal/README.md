# backend/internal/

Private Go implementation packages. Runtime composition lives under `cmd/`.

| Package | Current role |
|---|---|
| `core/mediation` | Shared decision/failure/final-record lifecycle |
| `core/enforcement` | Earlier thin CF wrapper; does not model registered metadata |
| `core/request` | Audit domain and persistence; controller owns PostgreSQL |
| `filter` | HTTP callback lifecycle; route selection, buffering, explicit denial and teardown |
| `sidecar` | Route/config loading and bounded asynchronous journal |
| `auditmtls` | Journal workload identity and authorization helpers |
| `bff` | gRPC append/read and read-only HTTP gateway adapters |

The AgentBridge transport adapter is implemented in `internal/agentbridge` and its runnable
orchestration is in `pkg/agentbridge`. Standalone supervisor and operator packages remain targets.
The existing mediation core is the common Go implementation they must reuse. No CE registry,
policy evaluator, direct CE client or eBPF loader belongs here. See [architecture](../../docs/architecture.md).
