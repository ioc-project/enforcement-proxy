# Docker Compose demos

These runnable profiles are grouped by execution mode. Financial, SRE and NOA MAS
support `ADAPTER=shadi` (direct SLIM) and `ADAPTER=envoy` (HTTP/mTLS).
Financial/SRE default to SHADi; NOA defaults to Envoy. NOA Envoy mediates 16
MAS A2A/MCP/LLM routes, while its UI calls the MAS directly. The retained NOA
SHADi adapter covers ingress/A2A, with MCP/LLM direct and rebuilt qualification pending.
SHADi containment is profile-specific; this
grouping does not imply that every profile uses containment or MLS.

- [SRE](agentbridge-sre/README.md)
- [Financial Assistant](financial-assistant/README.md)
- [NOA MAS](noa/README.md)
- [Controlled sender integration](../../scripts/README.md#shadi-sender-e2e)

Use the [unified launcher](../README.md#single-entry-point), for example
`make demo name=sre adapter=envoy infra=docker action=up`. Old per-demo targets
have been removed. Common fixtures remain in
[demos/shared](../shared/README.md), available to these and future Kubernetes demos.
