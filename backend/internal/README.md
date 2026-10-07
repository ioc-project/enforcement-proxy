# backend/internal/

Private Go implementation packages. Commands compose these packages. Native AgentBridge implementations remain
interoperability regression fixtures, without a public standalone runtime entry point.

| Package | Current role |
|---|---|
| `core/mediation` | Shared decision/failure/final-record lifecycle |
| `core/request` | Audit domain and persistence; controller owns PostgreSQL |
| `agentbridge` | Shared relay configuration and operator-owned route definitions |
| `agentbridge/a2a` | One-shot executor and A2A request handler |
| `agentbridge/mcp` | Tools session state machine and JSON-RPC validation |
| `agentbridge/slim` | Native sessions, peer identity, relay composition and metrics; `slim` build tag |
| `envoy` | HTTP callback lifecycle, route loading and authenticated peer/cluster binding |
| `runtimeconfig` | CF, audit and capture environment settings shared by both flavors |
| `auditjournal` | Bounded asynchronous journal client |
| `auditcodec` | Domain/protobuf mapping and append validation used by journal and BFF |
| `auditmtls` | Journal workload identity and authorization helpers |
| `bff` | gRPC append/read and read-only HTTP gateway adapters |

`cmd/ioc-shadi-hooks` composes hosted authorization; SHADi owns agent transport and execution.
Protocol children import the shared parent route model; the parent never imports its children.
Native SLIM and the Envoy ABI stay outside the transport-neutral core. The unused earlier
`core/enforcement` wrapper has been removed. Standalone supervisor and operator packages remain targets.
The existing mediation core is the common Go implementation they must reuse. No CE registry,
policy evaluator, direct CE client or eBPF loader belongs here. See [architecture](../../docs/architecture.md).
