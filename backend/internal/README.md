# backend/internal/

Private Go implementation packages. Commands compose these packages; trusted Rust
hosts own SHADi/SLIM transport outside the Go backend.

| Package | Current role |
|---|---|
| `core/mediation` | Shared decision/failure/final-record lifecycle |
| `core/request` | Audit domain and nonblocking writer interface |
| `shadiverifier` | Certificate-bound sender authorization and linked response ingestion |
| `envoy` | HTTP callback lifecycle, route loading and authenticated peer/cluster binding |
| `activity` | Optional Envoy proposed-activity publication through OTLP before CF evaluation |
| `operator` | Scoped CASA adoption, protected profiles, Istio composition and qualification |
| `runtimeconfig` | CF, audit and capture environment settings shared by both flavors |
| `auditdelivery` | Bounded volatile queue and direct CFN append |
| `transporttls` | Private adapter transport TLS helpers |
| `auditcodec` | CF-owned protobuf mapping and audit validation |

SHADi and the Envoy ABI stay outside the transport-neutral core. The unused earlier
`core/enforcement` wrapper has been removed. The standalone supervisor remains a target; the implemented operator composes the existing
Envoy/Go data plane without duplicating the mediation core. No CE registry,
policy evaluator, direct CE client or eBPF loader belongs here. See [architecture](../../docs/architecture.md).
