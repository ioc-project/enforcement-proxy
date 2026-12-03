# 0039 — The AgentBridge terminates MLS at the enforcement domain

> **Retired - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md) supersedes
> this SHADi/SLIM implementation commitment. The rationale and dated evidence below
> are historical, not current support or a postponed release. Envoy and OpenShell remain.

**Status:** Superseded by [0051](0051-retire-shadi-flavor-for-oss.md) on 2026-12-03. Originally accepted — 2026-10-08 by Jean (`jdiaconu`), the owner of the design under review.
This record is the security review `-02j.4` required. **No independent security review was
performed.** **Amends:** [0010](0010-slim-mediation-endpoint-flavor.md), whose confidentiality
consequence becomes an accepted position with stated guarantees, and the charter's MLS statements.
The relay design, the [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)
coverage boundary and the [0035](0035-proposed-delivery-sequencing.md) December scope are unchanged.

**Current topology clarification — 2026-11-18:** this review records the former terminating
relay. [0041](0041-shadi-sender-verifier-replaces-slim-relay.md) replaces that topology with
trusted sender hosts and direct peer SLIM transport. Its production MLS, credential custody
and bypass guarantees require separate qualification; this historical owner review does not
qualify the replacement. [0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md)
postpones SHADi beyond December.

## Context

`-02j.4` (opened 2026-07-30, due 2026-09-25) asked for a security review of the trade 0010 took:
the relay is a legitimate MLS member of each session it terminates, so governed traffic is
end-to-end encrypted between each agent and the enforcement domain, not between the agents.
The bead was closed on owner instruction on 2026-09-18 without a review. The SLIM specification,
architecture and demo scenario have since said the release obligation is unsatisfied, with no open
tracker. A status report on 2026-10-08 still listed the gate as open and overdue.

The case for plaintext at the bridge has moved twice since 0010:

- [0013](0013-allow-block-first-modify-and-inject-deferred.md) deferred `modify`/`inject`, and
  [0036](0036-cfn-enforcement-contract-v1.md) rejects them as executable actions. They no longer
  justify it.
- [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) made the proxy the
  only component that could put SLIM content into CF ingestion. 0036 (2026-10-02) withdrew that:
  the proxy submits a trace/span reference, and application instrumentation publishes the activity
  to OXP before authorization. Ingestion no longer justifies it either.

What still requires the adapter to be a session endpoint:

1. **Explicit denial.** A block is a protocol-native denial inside the caller's session: an A2A
   failed task or an MCP `isError` result. Silent non-delivery is forbidden
   ([SLIM spec](https://github.com/ioc-project/enforcement-proxy/blob/caec868fb16b832076411910b7ecdc899d301c65/docs/specs/slim-mediation.md#dispositions-on-slim)). Only a member of the caller's
   session can author that denial.
2. **Held-request integrity.** The [enforcement spec](../specs/enforcement-contract.md) requires
   evidence to match the final held arguments and destination. That cannot be checked over ciphertext.
3. **Authenticated source.** The source submitted to CF must come from the authenticated session,
   not from caller metadata.
4. **A2A over SLIMRPC has no MLS-off option.** The SLIMRPC channel creates every session with
   `mls_settings: Some(MlsSettings::default())` (`agntcy/slim` `crates/rpc/src/channel.rs`, read
   2026-10-08 at main `40ab350`; the `-02j.10` record found the same in SLIM 1.4.0), and the Go
   binding's `ChannelNewWithConnection` takes no MLS parameter. For A2A the choice is between
   terminating MLS and not mediating. Passing the session through untouched is not an option.

Two inputs from [0025](0025-the-agentbridge-mediates-with-slim-alone.md) also bear on it. SLIM's own
channel moderator holds group keys and decrypts on the channels it moderates, so SLIM already ships
an operator-run endpoint that can read plaintext. And MLS is optional per native session, so
some MAS already run without it.

Where plaintext can reach today (implementation state on main): the relay process memory for the
duration of the hold; and the audit journal's observed-message capture, bounded by
`AUDIT_CAPTURE_MAX_BYTES`, redacted by `AUDIT_REDACT_PATTERNS`, and readable through the controller
BFF and Explorer. Plaintext does not go to CF, which receives references only (0036), nor to OXP:
the AgentBridge publishes nothing, and
[0038](0038-black-box-activity-publication-at-the-mediation-boundary.md) (experimental) limits boundary
publication to Envoy.

The route credentials are symmetric. The bridge's ingress app is created with the source route's
shared secret and its egress app with the destination route's (`CreateAppWithSecret`), so the
enforcement domain holds credentials that authenticate as both route principals.

## Decision

**The AgentBridge relay terminates MLS at the enforcement domain.** This is accepted as the December
security position for point-to-point A2A/SLIMRPC and native MCP/SLIM, subject to the guarantees
below. The sign-off comes from the design owner, and this record says so.

### The comparison to sidecar TLS termination

**It holds in mechanism.** In both cases an operator-placed component inside the enforcement domain
holds the session keys, sees plaintext and re-originates the onward leg. Network positions on each
leg still see only ciphertext, and the downstream peer authenticates the proxy, not the original
caller.

**It does not hold in expectation.** TLS termination at a sidecar is an established operator norm.
End-to-end MLS is one of SLIM's headline properties and may be the reason the operator chose SLIM.
Three differences follow:

- **MLS group membership is the confidentiality boundary.** Each terminated session's group
  contains the bridge; the caller and the destination are never in one group.
- **Forward secrecy and post-compromise security hold per leg, not end to end.** A compromised
  bridge exposes everything it mediates until it is rekeyed or removed, and its shared route secrets
  let an attacker authenticate as either route principal. The bridge is the highest-value target in
  the deployment.
- **An operator who requires agent-to-agent opacity should not deploy the relay.** The
  [Hosted AgentBridge](0026-the-agentbridge-has-two-mediation-modes.md) mode mediates above MLS
  without terminating it. It comes after December, is cooperative and is gated on `P11`.

### Guarantees the enforcement domain must hold

These are normative for any deployment of the relay. The status column is implementation state on
2026-10-08, not verification.

| # | Guarantee | Status |
|---|---|---|
| G1 | **Endpoint only.** The bridge joins only sessions addressed to its own names, under its own identity, and never presents one peer's credential to the other. Mediation is visible: callers address the bridge and destinations see the bridge. | Holds for caller repointing. Controller steering of an existing name is unestablished (`-8gt`) and would need G1 re-checked |
| G2 | **MLS on both legs in the supported configuration.** `SLIM_REQUIRE_MLS=true` (the default) admits only MLS sessions on ingress, and the onward leg is re-encrypted. | Default in code and in deployment samples. MCP egress follows the flag; A2A egress always uses MLS |
| G3 | **No silent downgrade.** The bridge never accepts or opens a session weaker than the supported configuration requires. Non-MLS operation is only an explicit local compatibility switch. | `SLIM_REQUIRE_MLS=false` accepts both MLS and non-MLS sessions; demo/test-only |
| G4 | **Plaintext stays bounded.** It reaches only the relay process and the bounded, redacted audit capture. The proxy sends CF references only and publishes nothing to OXP on this path. Any new plaintext egress requires amending this ADR. | Holds on main. 0038 is proposed and Envoy-only |
| G5 | **Credential custody.** Distinct source and destination secrets of at least 32 bytes, each exclusive to one route, mounted from a secret store and never logged. MLS group state lives only in process memory and is discarded at session teardown. | Distinctness and length are enforced at startup. Secret-store mounting, logging and MLS state persistence are unverified |
| G6 | **Source identity comes from the session.** The source submitted to CF is the natively authenticated source, never caller metadata. | Implemented in the native listener; absent from the A2A compatibility listener |
| G7 | **The audit store is inside the trust boundary.** Each deployment sets the capture bound, configures redaction patterns and controls read access to the BFF and Explorer. A deployment that must not retain plaintext sets the bound below its item sizes so that only metadata is kept; there is no explicit off switch. | Writer mTLS with URI-SAN authorization is implemented. Reader access control and retention are deployment-owned and unqualified |
| G8 | **Disclosure.** Every deployment, demo and claim states that confidentiality is end to end between each agent and the enforcement domain. | Obligation 5 in the [scenario](../demos/scenario_oct_20.md) |

### Known limits accepted with this decision

- **Owner self-review.** No independent security review was performed. If release governance
  requires one, this ADR is the input to it, not a substitute.
- **A2A compatibility mode.** The legacy SLIMRPC listener selected by `SLIM_REQUIRE_MLS=false`
  neither verifies MLS nor authenticates the source, yet it still terminates the MLS session the
  caller's channel opens. Every current demo runs in this mode. Owner decision 2026-10-08: this does
  not block December. Evidence produced in this mode must state that the A2A source identity is
  caller-claimed, and it does not qualify G2, G3 or G6. `-02j.11` stays deferred.
- **Non-bypassability** remains contingent on the subscription ACL that could not be located (`-t5u`).
- **Point-to-point only.** Group channels (`-02j.2`) need plaintext at the hub and the moderator;
  extending this position to them requires an amendment.

### Rejected

- **Pass ciphertext through and enforce on the reference.** Since 0036 the decision is made on a
  reference, so the decision itself no longer needs plaintext. The position still does. In SLIM, only
  a routing node can forward a session it is not a member of; that is 0010's rejected data-plane
  hook, and it needs code inside AGNTCY's node. It also cannot author an explicit denial, cannot
  check held-request integrity, and works only for instrumented applications.
- **December supports non-MLS sessions only.** Considered on 2026-10-08 and withdrawn on the facts:
  A2A over SLIMRPC cannot open a non-MLS session. It would also make turning MLS off a prerequisite
  for mediation, which 0010 rejected as indistinguishable from a downgrade attack. That rejection
  stands.
- **Ship with the trade unreviewed.** The release would carry a trust boundary that no one owns.
- **Hosted mode as the December answer.** It comes after December and is gated on `P11`. It remains
  the path for operators who require agent-to-agent opacity.

## Consequences

- This record meets `-02j.4`'s acceptance criteria as an owner self-review: the sidecar comparison,
  the enforcement-domain guarantees and the rejection of turning MLS off. The bead stays closed and
  gains a note pointing here.
- Specs, architecture, charter and scenario stop saying the review is absent. They say it is
  owner-accepted without independent review, and that G2–G7 still need release verification.
- AgentBridge release evidence records `SLIM_REQUIRE_MLS`, the listener mode and the
  capture/redaction settings. Runs in compatibility mode count as integration evidence and are
  labelled as such.
- Verifying the guarantees marked unverified is follow-up work under `-02j`. It is not a December
  gate unless it is explicitly added to M8 (`-58t.7`).
- `-8gt` and `-t5u` are unchanged; this decision does not depend on AGNTCY engagement.
