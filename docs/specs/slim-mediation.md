# Spec - SLIM sender authorization

The AgentBridge flavor uses trusted SHADi hosts with upstream `AgentVerifier`.
The [sender contract](shadi-verifier.md) is the implementation specification.
[ADR 0041](../decisions/0041-shadi-sender-verifier-replaces-slim-relay.md)
supersedes the middle relay design for this flavor; Envoy is unchanged.

## What is mediated

Configured point-to-point A2A sends are held before transport until the shared
Go enforcement core returns explicit CF allow. The sender host sends directly
to the destination host over SLIM. There is no middle enforcement endpoint.
LLM HTTPS, MCP operations and group channels are outside this A2A coverage.
The [experimental native MCP sender](shadi-verifier.md#experimental-native-mcp-sender)
separately authorizes `tools/call` through the same Go verifier.

## Naming and registration

Operator configuration binds each host certificate to its MAS, source identity
and permitted destination DIDs. Receivers retain DID/signature/membership checks.
There is no external receiver authorization gate. Universal non-bypassability
remains outside this supported deployment boundary.

The [automatic setup contract](adapter-setup.md) requires the owner to supply the existing
canonical MAS, agent and MCP server IDs and exact workload references. Workspace stays `default`.
The shared Docker/Kubernetes controller propagates those IDs to supported host/workload settings
and generates the trusted registry, credentials and transport configuration without CFN reads or
name/URL matching. Host names, DIDs, SLIM names and activity references cannot supply missing
canonical IDs. Exact local references and supported deployment connections determine association.
See the [sender setup boundary](shadi-verifier.md#deployment-identities-and-generated-setup) and
[specification index](README.md).

Both the verifier and trusted sender host enforce the generated activation reference. A held allow
carries an epoch/generation and bounded validity; the host independently checks the protected file
or name-scoped Kubernetes binding before transport. Revocation, replacement and expiry reject that
allow, independently of CF failure posture.

## Admission control and non-bypassability

Workers must not possess host credentials or an alternate ungoverned path.
NOA has a narrow documented boundary and no SHADi filesystem/network restriction check
(the retired Financial demo had one). A compromised trusted host is outside
this model. Sender authorization alone is not a SLIM admission ACL.

## Dispositions on SLIM

Only explicit allow permits the host's transport invocation. Denial, invalid
input, unsupported actions, saturation, timeout and CF/API failure fail closed.
Replies and transport errors are correlated observations, not receiver decisions.

## Correlation

CF receives the published activity trace/span pair. The active send span,
SHADi evaluation ID and A2A message ID remain separate. No session ID is
fabricated. Content publication belongs to demo instrumentation, not the
reusable verifier or Go adapter.

## Verification and history

[ADR 0039](../decisions/0039-the-agentbridge-terminates-mls-at-the-enforcement-domain.md)
accepted the earlier relay's MLS termination boundary on the owner's review,
without independent review. ADR 0041 replaces that topology for AgentBridge;
it does not qualify production MLS, credential custody or deployment bypass
guarantees. Those still need evidence in the target deployment.

The [shared demo evidence](../../demos/docker-compose/noa/README.md) records real CF/OXP
allow, block and outage qualification for their dated scenarios. `make shadi-integration`
uses isolated real SHADi/SLIM, mTLS, Go authorization and direct CFN audit delivery with a
published-contract CF test double. It obtains generated configuration and real
cryptographic material through the production planner/materializer, and checks
activation revocation, concurrency and peer restart recovery. Test-only protocol
fixtures never participate in production setup. These results do not establish
real CF/CE policy acceptance or deployment-controller qualification. Current
unit tests separately cover physical credential binding and file/Kubernetes gates.

The old Go A2A/MCP relay, its images, exclusive dependencies and tests were
removed after that qualification on 2026-10-08. Historical implementation and
evidence remain in Git and the earlier ADRs. Native MCP relay enforcement is
[retired](mcp-mediation.md); these sender results do not establish production
MLS/security sign-off or Kubernetes qualification.
