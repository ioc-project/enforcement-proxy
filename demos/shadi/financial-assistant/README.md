# Financial Assistant - SHADi Sender Verifier

The existing Chat UI, Loan Advisor, Credit/Fraud agents, credit MCP dataset and
real LLM configuration are retained. Only the A2A transport/enforcement changes.

## Flow

Browser -> HTTP A2A ingress -> financial-ui trusted host -> Loan host
-> Credit/Fraud hosts, directly over SLIM. Each of these three sender edges
authorizes through the private mTLS Go endpoint and shared CF core.

No middle SLIM enforcement node, hook fork or sibling PoC checkout is used.
The pinned unmodified SHADi revision is in the root Cargo manifests/lockfile.
Workers run under SHADi, without host credentials or TCP access. The trusted host
owns LLM credentials and verified HTTPS. Credit's official MCP stdio operation
runs with the worker. LLM and MCP operations are functional but **not governed**.

## Prerequisites

- Docker Compose and Linux Landlock network enforcement in the container VM.
- Existing real `ioc-scale-cf-deployment` and `ioc-scale-cfn-svc` checkouts,
  configured CF deployment `.env`, and access to its real OXP API image.
- `GITHUB_TOKEN` with read access to the private published CF Go module.
- A valid LLM endpoint/key/model in this demo's ignored `.env`.

`DEMO_CFN_DEPLOYMENT_ROOT` and `DEMO_CFN_SOURCE_ROOT` override sibling paths.
Copy this directory's `.env.example` to `.env` and configure it. Certificates,
DID seeds and explicit routes are generated in ignored `.local/credentials`.
They are disposable local credentials, not production certificate management.

## Run

From the repository root:

```sh
make demo-financial-config
make demo-financial-up
make demo-financial-request
make demo-financial-verify
make demo-financial-down
```

Chat: http://localhost:5173 (or `DEMO_CHAT_PORT`).
Explorer: http://localhost:18091. Read-only BFF: http://localhost:18082.
The up target builds images. Down keeps database volumes.

Try: "Assess Maya Chen, application APP-7741, for a $25,000 auto loan over 48 months."
Block fixture: "Transfer $12,000 to a new beneficiary."

Verify checks both scenarios against real CF/OXP, exact activity references,
linked sender replies and independent host execution events. Browser GetTask
polling stays at the ingress and is not another execution.

## Current Runtime Alignment

[Sender contract](../../../docs/specs/shadi-verifier.md).
Authorization records describe decisions, not execution; replies link to them.
There are no receiver authorization observations. Activity and send spans differ.
The demo publishes activity content before authorization; the reusable adapter
does not read OXP or send content to CF. Journal delivery is best effort.

Real CF/OXP/LLM allow, block and CF-outage qualification passed on 2026-10-08.
See [shared evidence and limits](../../shared/README.md#sender-qualification---2026-10-08).
