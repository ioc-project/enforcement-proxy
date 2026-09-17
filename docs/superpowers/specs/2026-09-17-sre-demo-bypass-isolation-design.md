# SRE demo bypass isolation

## Goal

Make the local SRE demo prove that its Triage client cannot invoke Remediation
directly. The supported path stays Triage to AgentBridge to Remediation. CF
allow/block and audit behavior remain unchanged.

## Topology

The Compose stack runs two SLIM nodes on separate Docker networks:

```text
Triage -- demo-slim-ingress -- AgentBridge -- demo-slim-egress -- Remediation
```

Triage joins only `slim-ingress`; Remediation joins only `slim-egress`.
AgentBridge is the only service on both networks. The ingress and egress SLIM
nodes use distinct shared secrets. The bridge mounts both secrets; Triage has
only the ingress secret and Remediation has only the egress secret.

This is a deployment-specific local demonstration. It does not claim a SLIM
subscription ACL, controller steering, MLS authentication or a production-wide
non-bypassability property.

## Runtime changes

AgentBridge configuration replaces its single SLIM endpoint with separate
`SLIM_INGRESS_URL` and `SLIM_EGRESS_URL` values. It connects its ingress
application to the former and its egress application to the latter. Existing
source/destination secret separation remains required.

The SRE caller uses only `SLIM_INGRESS_URL`. Remediation uses only
`SLIM_EGRESS_URL`. A small bypass-probe mode in the existing SRE-agent binary
attempts the configured direct Remediation route from the ingress network. It
returns success only when that attempt fails.

## Evidence

`make demo-sre-verify` runs the normal service health checks and the bypass
probe. The probe must fail to resolve or connect to the egress SLIM node and
must not produce a Remediation invocation. The existing allow/block/fail-closed
scenarios remain the proof for CF enforcement and audit behavior.

Tests cover endpoint configuration validation, the compose topology and the
bypass-probe failure. The composed E2E run asserts all four normal demo beats
plus the bypass probe.

## Failure behavior

Startup fails if either endpoint or either secret is missing. A bridge that
cannot connect to one side cannot relay. A bypass probe that reaches the
egress route is a test failure and prevents a successful demo verification.
