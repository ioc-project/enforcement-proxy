# 0044 - SHADi host application evidence

**Status:** Accepted - 2026-10-20, Rafael requested applied-outcome parity with Envoy.
**Amends:** [0041](0041-shadi-sender-verifier-replaces-slim-relay.md), only its prohibition on sender application evidence and decision metrics for linked records.

## Context

The verifier knows CF's authorization; only the trusted host knows whether it applied
that decision. Authorization-only metrics therefore report unspecified outcomes even
when the host observed an allowed reply. Treating CF allow as applied would hide
local failure or cancellation.

## Decision

Keep immutable authorization records with unspecified application states. Extend the
existing linked response observation with the canonical record's returned disposition,
applied outcome, upstream invocation and degradation fields. These repeat the
received verdict and describe the host's application, not a second CF decision or
successful remote business execution. Metadata-only authorizations remain unchanged.

The host retains receipts for explicit denials and classified verifier failures as
well as allows. It reports blocked/not_called, degraded/not_called, or allowed with
attempted/completed transport evidence. Unsupported modify/inject remains fail closed.
A missing, malformed or expired receipt cannot invent an authorization link.

Metrics count each authorization once, replacing its unknown application with the
first fully matching host confirmation. Match the authorization UUID, MAS, source,
destination, activity trace/span, protocol/route, evaluation/message/send IDs and
returned decision/failure classification. A duplicate cannot add a decision; a legacy
reply cannot replace a confirmation. Missing or unmatched confirmations stay unknown.
Raw audit rows remain separate and immutable; general row counts include both.

## Compatibility and qualification

Existing reply-only observations remain valid and unspecified. Deploy the updated
mediation-core and verifier before the host; older readers may reject new application
evidence. No CF protobuf or audit field numbers change. Journal delivery remains
bounded and best effort. Tests and named live runs establish qualification separately;
this decision does not claim a completed live rollout or production security.
