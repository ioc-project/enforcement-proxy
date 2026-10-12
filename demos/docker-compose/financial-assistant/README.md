# Financial Assistant - SHADi or Envoy

The existing Chat UI, Loan Advisor, Credit/Fraud agents, credit MCP dataset and
real LLM configuration are retained. Select `ADAPTER=shadi` (default) or
`ADAPTER=envoy`; both use the same CF/OXP, mediation-core, PostgreSQL and Explorer.
The directory remains at its existing path for compatibility.

## Flow

**SHADi:** Browser -> HTTP A2A ingress -> financial-ui trusted host -> Loan host
-> Credit/Fraud hosts, directly over SLIM. Each of these three sender edges
authorizes through the private mTLS Go endpoint and shared CF core.

No middle SLIM enforcement node, hook fork or sibling PoC checkout is used.
The pinned unmodified SHADi revision is in the root Cargo manifests/lockfile.
Workers run under SHADi, without host credentials or TCP access. The trusted host
owns LLM credentials and verified HTTPS. Credit's official MCP stdio operation
runs with the worker. LLM and MCP operations are functional but **not governed**.

**Envoy:** Browser -> HTTP A2A ingress -> mTLS Envoy -> Loan HTTP agent
-> mTLS Envoy -> Credit/Fraud HTTP agents. The official A2A Python SDK carries
messages; the existing Wasm traceparent and Go enforcement filters mediate the
three configured edges. Source identity binds to the verified client certificate
URI SAN, destination to the resolved upstream cluster, never caller ID headers.
Envoy terminates this explicit local TLS listener; this is not HTTPS interception.

Envoy mode neither builds nor starts SHADi/SLIM. Python runs normally, owns its LLM
credentials, and uses the same business functions and Credit MCP stdio fixture.
This mode demonstrates configured mediation, **not sandbox containment**: direct
HTTP access on the Compose network is outside the governed path. LLM/MCP are
ungoverned in both modes. Agent ports are not published to the host.

## Prerequisites

- Docker Compose; Linux Landlock network enforcement is required for SHADi only.
- Existing real `ioc-scale-cf-deployment` and `ioc-scale-cfn-svc` checkouts,
  configured CF deployment `.env`, and access to its real OXP API image.
- `GITHUB_TOKEN` with read access to the private published CF Go module.
- A valid LLM endpoint/key/model in this demo's ignored `.env`.

`DEMO_CFN_DEPLOYMENT_ROOT` and `DEMO_CFN_SOURCE_ROOT` override sibling paths.
Copy this directory's `.env.example` to `.env` and configure it. Certificates,
DID seeds and explicit routes are generated in ignored `.local/credentials`.
Envoy has separate local mTLS credentials in `.local/envoy-credentials`.
They are disposable local credentials, not production certificate management.

## Run

From the repository root:

```sh
ADAPTER=shadi make demo name=financial-assistant action=up
ADAPTER=shadi make demo name=financial-assistant action=request
ADAPTER=shadi make demo name=financial-assistant action=verify

# Switch the same demo to Envoy; no down or database reset needed.
ADAPTER=envoy make demo name=financial-assistant action=up
ADAPTER=envoy make demo name=financial-assistant action=request
ADAPTER=envoy make demo name=financial-assistant action=verify

# Switch back, or stop either mode.
ADAPTER=shadi make demo name=financial-assistant action=up
make demo name=financial-assistant action=down
```

Chat: http://localhost:5173 (or `DEMO_CHAT_PORT`).
Explorer: http://localhost:18091. Read-only BFF: http://localhost:18082.
The up target builds only the selected adapter and shared images, removes the
previous Financial workload path, then starts the selected one. Shared database
volumes and audit history survive switching. Ports and Chat UI stay the same.
In-flight demo tasks are interrupted by switching; finish them first.
Down removes both known Financial adapter paths and stops the shared demo stack,
without deleting volumes. Keep the same Compose project and environment for
every command. `ADAPTER` is a shell/Make setting, not read from the demo env file;
you may `export ADAPTER=envoy` for a terminal session.

SRE and NOA also support both adapters. NOA Envoy governs MAS A2A/MCP/LLM;
its UI calls the MAS directly. The [unified demo launcher](../../README.md#single-entry-point)
accepts `make demo name=financial-assistant adapter=envoy infra=docker`.
This selector is separate from the standalone runtime's `RUNTIME_FLAVOR`.

Try: "Assess Maya Chen, application APP-7741, for a $25,000 auto loan over 48 months."
Block fixture: "Transfer $12,000 to a new beneficiary."

Verify checks both scenarios against real CF/OXP, exact activity references,
linked sender replies (SHADi) or completed mediation records (Envoy), and
independent agent execution events. Browser GetTask
polling stays at the ingress and is not another execution.

## Current Runtime Alignment

[Sender contract](../../../docs/specs/shadi-verifier.md).
SHADi authorization records describe decisions, not execution; replies link to them.
There are no receiver authorization observations. Activity and send spans differ.
The demo publishes activity content before authorization; the reusable adapter
does not read OXP or send content to CF. Journal delivery is best effort.
Envoy retains its existing final-record semantics, including applied outcome
and upstream completion. Switching does not relabel historical records.

Real CF/OXP/LLM allow, block and CF-outage qualification passed on 2026-10-08.
See [shared evidence and limits](../../shared/README.md#sender-qualification---2026-10-08).

The adapter-switch qualification also passed on 2026-10-08:
Envoy allow produced three final records and three executions; block and CF outage
each produced one final record and zero executions. Switching back to SHADi
produced three authorizations/linked replies/executions for allow and zero
executions for block. Earlier audit records survived and inactive adapter
containers were removed. Local evidence is under
`integration-results/financial/{envoy,shadi}/`.
`make financial-http-test` checks the HTTP SDK path, polling, publication
failure, denial/error distinction, and certificate-bound Envoy configuration.
