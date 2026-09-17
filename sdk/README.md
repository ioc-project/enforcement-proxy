# sdk/

Unscheduled, unimplemented in-process interceptor SDK target. It requires application adoption
and supplies no non-bypassability guarantee. The under-30-minute adoption KPI belongs to this future
path, not a current quickstart. It is distinct from an OpenTelemetry instrumentation SDK.

The future SDK must preserve the accepted enforcement and audit semantics, with an explicit
language/reuse decision when scheduled. Proxy-owned audit stubs currently live in `backend/api/server`;
CF enforcement stubs are consumed from CF's module. This directory does not contain generated
clients, and `backend/api` does not own or generate the CF schema.
