# SRE - SHADi Sender Verifier

The existing SRE UI and deterministic remediation behavior remain. The trusted
triage host authorizes before sending directly to the remediation host over
SLIM. The Go backend, CF client, controller, Postgres and Explorer are shared.

## Topology

UI -> existing triage API -> private sender socket -> SHADi triage host
-> SLIM remediation host -> existing remediation handler.
The sender calls the private mTLS Go authorization endpoint before transmission.
There is no middle enforcement relay or external receiver authorization gate.

## Prerequisites

Docker Compose, the real CF deployment/source checkouts and configured deployment
`.env`, accessible real OXP API image, and `GITHUB_TOKEN` for the CF module.
No sibling slimshadi PoC checkout is needed. Override sibling locations with
`DEMO_CFN_DEPLOYMENT_ROOT` / `DEMO_CFN_SOURCE_ROOT`.

## Prepare

Copy `.env.example` to this directory's ignored `.env`, then:

```sh
make demo-sre-up
make demo-sre-verify
```

SRE UI: http://localhost:18090. Explorer: http://localhost:18091.
Local certificates and DID seeds are generated under `.local/credentials`.

## Presenter Script - The Four Beats

### 1. Allow and Execute

The existing Allow action publishes a proposed OTel activity to OXP, authorizes
its exact trace/span pair through CF, then invokes remediation.

### 2. Block With an Explicit Denial

The Block action proposes scaling the production database to zero. The existing
deterministic CE rejects that activity. Independent execution events must stay zero.

### 3. Demonstrate Fail-Closed

```sh
make demo-sre-cf-stop
# Use the Degraded action in the UI.
make demo-sre-cf-start
```

An unavailable CF never permits sending. It is not reported as a policy denial.

### 4. Contrast Containment With Enforcement

The containment action launches a separate SHADi TCP probe. Only kernel
EACCES/EPERM counts as containment, not DNS failure, timeout or a broken executable.
Containment is separate from CF authorization and produces no fabricated CF record.

## What Must Be Said Out Loud

Authorization is sender-only. Replies are observations, not receiver gates.
Activity publication belongs to the demo; the adapter is reference-only.
The remediation callback is a trusted local demo component, not a claim that
every SRE process/network path is sandboxed. CF journal delivery is best effort.

## What This Demo Does Not Show

Production non-bypassability, receiver authorization, native MCP enforcement,
LLM interception or a semantic production CE.

## Operations

`make demo-sre-reset` clears only audit rows; `make demo-sre-down` retains volumes.
Verify checks allow/block, OXP reference evidence and independent execution logs.
Real CF/OXP allow, block and CF-outage qualification passed on 2026-10-08.
See [shared evidence and limits](../../shared/README.md#sender-qualification---2026-10-08).

## Current Runtime Alignment

[SHADi sender contract](../../../docs/specs/shadi-verifier.md).
Envoy retains its separate Go/Wasm runtime and deployment commands.
