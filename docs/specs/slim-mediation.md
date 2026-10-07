# Spec — hosted SLIM mediation (Enforcement Proxy)

The current executable SLIM flavour uses experimental hosted SHADi sender and
receiver hooks calling `cmd/ioc-shadi-hooks`. On 2026-10-07 the old terminating
Go relay was fully retired, including native A2A/MCP protocol fixtures and builders.
Historical relay design and evidence remain in dated ADRs and Git history, not
as a current executable profile.

## What is mediated

The trusted host publishes a proposed SDK activity before authorization.
SHADi sender authorization precedes transport; receiver authorization follows
verified message handling and precedes protected worker/callback execution.
The Go hooks service calls CFN through the shared mediation core and journals
authorization evidence. It neither publishes activity nor reads OXP.

The [Financial](../../demos/docker-compose/financial-assistant/README.md),
[SRE](../../demos/docker-compose/agentbridge-sre/README.md) and
[NOA](../../demos/docker-compose/noa-trip-planner/README.md) demos define their exact
protected operations. Internal NOA protects only schedule delegation.
MCP/LLM calls and unrelated internal agent legs are not blanket coverage.

## Naming and registration

Operator configuration binds hosted identities and routes. Request-supplied
labels do not select arbitrary destinations or establish authenticated identity.
The retained demo container name `ioc-scale-demo-agentbridge` runs the hooks
service, not the old relay.

## Topologies

### Point-to-point — hosted A2A/SLIMRPC

A trusted source and destination use direct hosted transport with two authorization
gates. There is no intermediary Go relay or separately deployed SLIM routing node
for the protected hosted operation. This is not production admission-control proof.

### Group channels — L9 episodes

Deferred: no group mediation runtime is established here.

## Mediation modes

[ADR 0039](../decisions/0039-experimental-shadi-hooks-reuse-the-enforcement-core.md)
records the experimental pinned SHADi host. SRE, NOA ingress and Financial also
offer `ADAPTER=envoy`, a separate HTTP/mTLS path, not a SHADi hop.
Internal NOA schedule delegation supports SHADi only.

## Admission control and non-bypassability

Hosted identity/gate tests do not prove production non-bypassability or universal
SLIM steering. Trusted hosts and NOA callbacks are explicit trust boundaries.
Retiring native relay fixtures does not resolve the historical MLS security
review or upstream extension/support requirements.

## The optional containment layer

SRE/Financial SHADi workers have separately qualified kernel restrictions.
Containment adds no CF decision or enforcement coverage. Envoy destinations and
NOA HTTP/UDS callbacks are trusted-process integration, not sandbox evidence.

## Dispositions on SLIM

ALLOW permits the protected operation; BLOCK stops it before execution.
Unavailable CFN/context is fail-closed DEGRADED, not an invented policy BLOCK.
Hook audit applied outcome/upstream state remain unspecified. Independent
destination counters establish execution. Unsupported dispositions fail explicitly.

### Attribution of injected messages

Modify/inject remain unsupported; no synthetic fabric attribution is invented.

### Buffering and latency

Canonical proposed payloads are capped at 65,536 UTF-8 bytes. Escaped hook JSON
has a separate envelope bound. Callback execution, cleanup and response reads
are bounded as documented in [validation](../../demos/shared/VALIDATION.md);
these tests are not production memory/concurrency or latency qualification.

## Correlation

Both hosted gates preserve the same proposed activity trace/span reference.
Message IDs are not trace IDs. Exact SDK/OXP/ClickHouse binding and received
canonical bytes/hash are checked by the live qualifiers.

## What the submitted item must carry

CF receives its published reference-only contract and registered metadata;
content is not added to `extra`. The demo CE resolves content through OXP.
Identity and route mapping remain operator-owned and adapter-validated.

## Open

Production CF/CE, upstream SHADi support, admission/bypass resistance and release
qualification remain separate obligations. The [retired native MCP profile](mcp-mediation.md)
is not an implemented replacement. ADR 0035's accepted native MCP release scope
is not fulfilled by removal of that implementation or by functional Financial MCP.
