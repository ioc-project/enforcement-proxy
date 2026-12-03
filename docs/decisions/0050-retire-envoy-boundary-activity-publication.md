# 0050 — Retire Envoy boundary activity publication

**Status:** Accepted — 2026-12-03, by Rafael Silva's instruction to remove the opt-in Envoy mode.
**Supersedes:** The experimental Envoy request publisher in [0038](0038-black-box-activity-publication-at-the-mediation-boundary.md).

## Decision

Envoy authorizes requests using existing activity references. Retire `activity_profile: boundary`
and its OTLP publisher settings. Envoy rejects route specs that select the retired profile.
Application telemetry and Istio transport correlation supply references as configured.
CFN audit delivery and SHADi retain their existing contracts.
