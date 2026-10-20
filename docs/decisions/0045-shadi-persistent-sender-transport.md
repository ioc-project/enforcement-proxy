# 0045 - Persistent SHADi sender transport

**Status:** Accepted - 2026-10-20, Rafael requested fixes for SHADi delegation timeouts without extending the decision timeout.
**Amends:** [0041](0041-shadi-sender-verifier-replaces-slim-relay.md), only the use of the experimental per-task adapter inside the trusted sender host.

## Context

Live NOA calls spent 1.5–3s preparing a new SLIM connection and application before
entering the verifier. The application carries an absolute 2s decision deadline,
so some sends arrived at authorization with insufficient or no remaining budget.
Changing thread counts did not remove these failures.

## Decision

Use upstream public `A2AChannelBuilder` with the existing `AgentVerifier` contract.
Retain the SLIM service, mTLS connection, DID-authenticated application and runtime
per destination. Prepare explicitly configured outgoing peers before ingress
readiness. NOA derives that list from its routes; receiver startup comes first.
Older host configurations default to lazy connection.

Every message retains its own signature, recipient DID, session, message ID and
fresh policy gate. DID proof is checked before policy. Never reuse an allow verdict,
retry a business message, extend the absolute deadline or add a receiver policy gate.
Connection preparation sends no business task. Per-message channel cleanup and
host shutdown release their respective resources. The pinned SDK remains unmodified.

## Qualification

Unit, concurrent transport, deny/outage and live CF/OXP runs qualify implementation
separately. A healthy socket proves preparation, not successful business execution
or production deployment. Connection loss still fails the affected send closed.
