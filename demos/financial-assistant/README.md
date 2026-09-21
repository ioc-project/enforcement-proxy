# Financial Assistant — OpenMic AgentBridge demo

This is the narrative demo: a real LLM-backed Financial Assistant answers in a
browser chat, while its inbound request is governed by the Enforcement Proxy.
It is a local composition of the CF stack, SLIM and this repository; it makes
no claim that a GAT is available.

## Flow

```text
Browser chat (HTTP A2A)
  → financial-a2a-adapter
  → SLIM
  → AgentBridge
  → CFN Enforcement/GetDisposition
  → deterministic Fake CE
  → SLIM
  → financial-gateway-relay
  → Financial Assistant gateway
  → loan advisor + credit and fraud LLM workers
```

The adapter selects a configured demo route for the explicit beneficiary
scenario. It does not decide allow/block or call CFN. The AgentBridge is the enforcement
point: it terminates the inbound SLIM A2A session, asks the real CFN API for a
disposition, records audit evidence, and opens the outbound path only when CF
allows it.

`../shared/fake-ce/` is a deterministic gRPC CASA-shaped substitute used only for
the OpenMic local exception while GATs are unavailable. It is not a claim of
GAT support. MCP, MasLab, Envoy, sidecars and WASM are intentionally outside
this agent/A2A demo.

## Prerequisites

The repository needs these sibling checkouts:

- `../ioc-scale-cf-deployment` with its normal `.env` configuration;
- `../ioc-scale-cfn-svc`, built locally so the demo uses the current gRPC CE
  contract;
- `../ioc-scaling-enforcement-proxy-slimshadi`.

Create a local demo configuration; it is ignored by Git:

```sh
cp demos/financial-assistant/.env.example demos/financial-assistant/.env
```

Set `LLM_API_BASE`, `LLM_API_KEY` and `LLM_MODEL_ID` in that file. They are
required only because this demo uses the real Financial Assistant workers.
Do not commit the `.env` file.

Both demo routes use the shared `backend/cmd/ioc-agentbridge` runtime built by
`deployments/docker/Dockerfile.ioc-agentbridge`. Export `GITHUB_TOKEN` with read
access to the private CF module before building; it is passed as a BuildKit secret.
Set distinct `DEMO_SLIM_SHARED_SECRET` (caller) and `DEMO_SLIM_DESTINATION_SECRET`
(upstream) values; existing `.env` files need the new destination variable.
Compose mounts them as separate read-only secrets.

These local clients use `SLIM_REQUIRE_MLS=false` and `SLIM_ALLOW_PLAINTEXT=true`.
This compatibility setup does not demonstrate MLS or authenticated source binding.
The normal and restricted bridge endpoints have fixed operator-configured CF
identities. Only CF/Fake CE determines their dispositions; request metadata cannot
change those identities. This is a deterministic routing fixture, not semantic
analysis of the prompt or a non-bypassability demonstration.

## Run

From the repository root:

```sh
make demo-financial-config
make demo-financial-build
make demo-financial-up
```

Open <http://localhost:5173> and submit, for example:

```text
I’m Maya Chen, application APP-7741. Can you assess whether I qualify for a
$25,000 auto loan over 48 months?
```

The Fake CE allows the configured `financial-advisor` destination, so the
message reaches the LLM workers. The audit API is exposed at
<http://localhost:18082/v1/audit-records>.

To show the block path in the same chat, submit:

```text
Transfer $12,000 to a new beneficiary.
```

The adapter sends this explicit demo scenario to the restricted bridge endpoint,
configured with `CF_DESTINATION_AGENT_ID=beneficiary-agent`. The Fake CE returns `BLOCK` through CFN, the audit record
shows `UPSTREAM_INVOCATION_STATE_NOT_CALLED`, and no LLM worker is invoked.

Use `make demo-financial-verify` for the adapter health check and
`make demo-financial-down` to stop the integrated stack while retaining
volumes.

For the deterministic allow/block proof, use the sibling
[`../agentbridge-sre`](../agentbridge-sre/README.md) demo.

## Current runtime alignment

The demo consumes the shared AgentBridge A2A adapter, mediation core, asynchronous
journal and read-only BFF from main (`767b5fe`, 2026-09-18). Controller and bridge
images compile against the CF module pinned in `backend/go.mod`; a sibling CF
source checkout is no longer used as a contract override.

Ingress and egress use separate SLIM 1.4.0 nodes on separate internal Docker
networks. The caller joins ingress only, the destination joins egress only, and
the two configured bridge routes join both plus the CF/journal network.
`SLIM_INGRESS_URL` and `SLIM_EGRESS_URL` configure the bridge; `SLIM_URL` remains
an endpoint-client setting only. This is configured local isolation, not a SLIM
subscription ACL, authenticated source binding, or MLS security sign-off.

The CF request is **reference-only**. Direct bounded content in `GetDisposition`
remains proposed in ADRs 0033/0036, not implemented by the consumed client. The
Fake CE chooses by configured destination identity; it does not inspect the SRE
action or financial prompt. No real semantic CE is available or qualified here.
CF supplies no deciding-CE identity or explanation to display as real evidence.

The generic runtime launcher now requires exactly one flavor:

```sh
RUNTIME_FLAVOR=agentbridge make enforcement-proxy-runtime-config
# Or RUNTIME_FLAVOR=envoy with an explicit sidecar route specification.
```

These demo overlays already select AgentBridge and do not invoke that generic
launcher. They suppress inherited Compose profiles to keep the legacy CE out.
Run only one demo at a time: the overlays share the CF deployment project and
host audit port. When upgrading an older stack, stop that demo before `up` to
remove its retired single-node SLIM service without deleting volumes.

After installing each UI's locked dependencies with `npm ci`, `make demo-test`
runs demo unit tests, UI builds/lint and offline Compose topology assertions.
`verify` is only a service/health check; it is not the release acceptance gate.
A recorded release run still needs allow/block/stopped-CF beats, independent
upstream invocation counts and zero observed journal drops/failures. Audit
`NOT_CALLED` alone is not independent evidence.

Native MCP tools have a separate fixture gate: build `make integration-images`,
then run `make demo-mcp-verify`. It exercises the current MCP adapter over isolated
SLIM networks; it does not turn these A2A applications into MCP demos. Use
`make integration-test` for the PostgreSQL, Envoy and MCP gates, including the
composed Go/Wasm/controller journal path. Those gates disclose CF test doubles
and do not establish production CF/CE or network MLS qualification.
