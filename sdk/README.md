<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# sdk/

Unscheduled, unimplemented in-process interceptor SDK target. It requires application adoption
and supplies no non-bypassability guarantee. The under-30-minute adoption KPI belongs to this future
path, not a current quickstart. It is distinct from an OpenTelemetry instrumentation SDK.
No cluster is required by the target, but a reachable CF/CE service still is. The SDK would
apply CF decisions rather than invoke CEs directly or introduce local policy. Full CF tracing
and any second-language parity remain separate future work.

The future SDK must preserve the accepted enforcement and audit semantics, with an explicit
language/reuse decision when scheduled. Enforcement and audit stubs are consumed from CF's
module; there are no proxy-owned audit stubs. This directory does not contain generated clients.
`backend/api` contains external OpenShell bindings and does not own or generate the CF schema.
