# backend/internal/

Private Go implementation packages. Commands compose these packages; trusted Rust
hosts own SHADi/SLIM transport outside the Go backend.

| Package | Current role |
|---|---|
| `core/mediation` | Shared decision/failure/final-record lifecycle |
| `core/request` | Audit domain and persistence; mediation-core owns PostgreSQL |
| `shadiverifier` | Certificate-bound sender authorization and linked response ingestion |
| `envoy` | HTTP callback lifecycle, route loading and authenticated peer/cluster binding |
| `runtimeconfig` | CF, audit and capture environment settings shared by both flavors |
| `auditjournal` | Bounded asynchronous journal client |
| `auditcodec` | Domain/protobuf mapping and append validation used by journal and BFF |
| `auditmtls` | Journal workload identity and authorization helpers |
| `bff` | gRPC append/read and read-only HTTP gateway adapters |

SHADi and the Envoy ABI stay outside the transport-neutral core. The unused earlier
`core/enforcement` wrapper has been removed. Standalone supervisor and operator packages remain targets.
The existing mediation core is the common Go implementation they must reuse. No CE registry,
policy evaluator, direct CE client or eBPF loader belongs here. See [architecture](../../docs/architecture.md).
