# backend/api/

Proxy-owned `ioc.proxy.v1` audit schema and generated Go/gRPC/grpc-gateway stubs.
`ioc-mediation-core` registers AuditService for internal append/read; audit HTTP endpoints are read-only. SettingsService exposes the process-local mode over
`GET /v1/settings` and `PATCH /v1/settings` (no separate admin token or new CORS handling).
The proto also contains an unregistered EnforcementService placeholder, not the CF server.

- `spec/`: audit proto and Buf configuration. This repository owns its schema/migrations.
- `server/`: generated code; regenerate via root `make proto-generate`, never edit by hand.
- No `client/` REST SDK or propagator API is implemented here.

CF owns `ioc.cf.enforcement.v1`; `pkg/cfenforcement` consumes its pinned generated Go module and
is composed into the Envoy runtime. The published CF service has GetDisposition, not GetInfo.
`ioc.cf.tracing.v1` is deferred architecture with a draft on a separate branch, not a current
imported/emitting dependency. See [contracts](../../docs/specs/README.md).
