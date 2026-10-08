# Docker Compose demos

These runnable profiles are grouped by execution mode. They currently use SLIM and
the AgentBridge enforcement adapter. SHADI containment is profile-specific; this
grouping does not imply that every profile uses containment or MLS.

- [SRE](agentbridge-sre/README.md)
- [Financial Assistant](financial-assistant/README.md)
- [NOA ingress](noa-trip-planner/README.md)
- [NOA internal A2A](noa-a2a/README.md)
- [Controlled sender integration](../../scripts/README.md#shadi-sender-e2e)

Run the existing `make demo-*` targets from the repository root. Common fixtures remain in
[demos/shared](../shared/README.md), available to these and future Kubernetes demos.
