# Docker Compose demos

These runnable profiles are grouped by execution mode. The NOA MAS
supports `ADAPTER=shadi` (direct SLIM) and `ADAPTER=envoy` (HTTP/mTLS) and defaults
to Envoy. NOA Envoy mediates 16
MAS A2A/MCP/LLM routes, while its UI calls the MAS directly. The retained NOA
SHADi adapter covers ingress/A2A and experimental native MCP `tools/call`; LLM stays direct.
See the NOA guide for dated qualification evidence and the MCP fork dependency.
SHADi containment is profile-specific; this
grouping does not imply that every profile uses containment or MLS.

- [NOA MAS](noa/README.md)
- [Controlled sender integration](../../scripts/README.md#shadi-sender-e2e)

Use the [unified launcher](../README.md#single-entry-point), for example
`make demo name=noa adapter=envoy infra=docker action=up`. Old per-demo targets
have been removed. The bootstrap script, Envoy setup, SHADi credential generator and verification helpers live
with the demo in [noa](noa/README.md). The SHADi host itself is `ioc-shadi-host`, built from
[`crates/ioc-shadi-host`](../../crates/ioc-shadi-host) and published as an image
(see [deployments](../../deployments/README.md#shadi-host-image)).
