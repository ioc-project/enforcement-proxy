# Docker Compose demos

These profiles are grouped by execution mode and use hosted SHADi hooks or the separate
Envoy HTTP adapter. SHADI containment is
profile-specific; this grouping does not imply that every profile uses containment or MLS.

- [SRE](agentbridge-sre/README.md)
- [Financial Assistant](financial-assistant/README.md)
- [NOA ingress](noa-trip-planner/README.md)
- [NOA internal A2A](noa-a2a/README.md)

Run the existing `make demo-*` targets from the repository root. Common fixtures remain in
[demos/shared](../shared/README.md), available to these and future Kubernetes demos.
