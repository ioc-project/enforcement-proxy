# Financial Assistant — OpenMic AgentBridge demo

This is the narrative demo: a real LLM-backed Financial Assistant answers in a
browser chat, while its inbound request is governed by the Enforcement Proxy.
It is a local composition of the CF stack, SLIM and this repository; it makes
no claim that a GAT is available.

## Flow

```text
Browser chat (HTTP A2A)
  → financial-a2a-adapter
      → OTel proposed activity → collector → OXP / ClickHouse
      ← OXP read visibility (before submission)
  → SLIM
  → AgentBridge
  → CFN Enforcement/GetDisposition
      → deterministic Fake CE → OXP context lookup
      ← content-based demo decision
  ← disposition applied by AgentBridge
  → SLIM
  → financial-gateway-relay
  → Financial Assistant gateway
  → loan advisor + credit and fraud LLM workers
```

The credit specialist also calls the internal MCP tool route:

```text
credit-bureau-agent
  → MCP tools/call over the SHADi gateway
  → credit-bureau-mcp
```

The adapter selects a configured demo route for the explicit beneficiary
scenario. It does not decide allow/block or call CFN. The AgentBridge is the enforcement
point: it terminates the inbound SLIM A2A session, asks the real CFN API for a
disposition, records audit evidence, and opens the outbound path only when CF
allows it.

`../../shared/fake-ce/` is a deterministic gRPC policy-engine substitute used only
for the OpenMic local exception while GATs are unavailable. It is not a claim
of GAT support. The browser ingress remains A2A; the credit evidence lookup is
the native MCP-over-SLIM branch inside the Financial Assistant. MasLab, Envoy,
sidecars and WASM remain outside this demo.

## Prerequisites

The repository needs these sibling checkouts:

- `../ioc-scale-cf-deployment` with its normal `.env` configuration;
- `../ioc-scale-cfn-svc`, built locally so the demo uses the current gRPC CE
  contract;
- `../ioc-scaling-enforcement-proxy-slimshadi`.

Create a local demo configuration; it is ignored by Git:

```sh
cp demos/docker-compose/financial-assistant/.env.example demos/docker-compose/financial-assistant/.env
```

Set `LLM_API_BASE`, `LLM_API_KEY` and `LLM_MODEL_ID` in that file. They are
required only because this demo uses the real Financial Assistant workers.
Do not commit the `.env` file.

The demo uses one shared `backend/cmd/ioc-agentbridge` runtime built by
`deployments/docker/Dockerfile.ioc-agentbridge`. Export `GITHUB_TOKEN` with read
access to the private CF module before building; it is passed as a BuildKit secret.
Set distinct `DEMO_SLIM_SHARED_SECRET` (caller) and `DEMO_SLIM_DESTINATION_SECRET`
(upstream) values; existing `.env` files need the new destination variable.
Compose mounts them as separate read-only secrets.

These local clients use `SLIM_REQUIRE_MLS=false` and `SLIM_ALLOW_PLAINTEXT=true`.
This compatibility setup does not demonstrate MLS or authenticated source binding.
The demo has one operator-configured bridge route and one CF destination identity.
The adapter publishes the actual proposed A2A message to the deployment's OTLP collector,
waits for OXP read visibility, and carries that activity's pair to AgentBridge.
The Fake CE reads the scoped activity from OXP during CFN evaluation and applies the demo's
deterministic content rules. See [shared fixtures](../../shared/README.md) for timing, cache,
sampling, integrity and evidence limits.
The Go SLIMRPC participants and AgentBridge propagate `traceparent` in SLIM
metadata directly. This flavor does not use Envoy or the Envoy-hosted Wasm
traceparent extension.
Flow logs include the proposed activity `trace_id` and `span_id`, publication visibility,
OXP context lookup and disposition. Verify the exact pair in ClickHouse and compare the
stored message with the proxy's submitted form to establish a particular run's correlation.

## Run

From the repository root:

```sh
make demo-financial-config
make demo-financial-build
make demo-financial-up
```

Open <http://localhost:5173> for the Financial Assistant and
<http://localhost:18091> for the Enforcement Explorer. The Explorer calls the
read-only BFF directly at <http://localhost:18082>; the controller permits this
cross-origin browser request with its read-only CORS policy. In the chat, submit,
for example:

```text
I’m Maya Chen, application APP-7741. Can you assess whether I qualify for a
$25,000 auto loan over 48 months?
```

The Fake CE allows the ordinary activity read from OXP, so the message reaches the LLM workers.
The credit-bureau agent obtains the application evidence through the
`summarize_credit_file` MCP tool before producing its recommendation.
The audit API is exposed at
<http://localhost:18082/v1/audit-records>.

To show the block path in the same chat, submit:

```text
Transfer $12,000 to a new beneficiary.
```

The adapter publishes the proposed message and sends it through the same AgentBridge route.
The Fake CE reads that activity from OXP and returns `BLOCK` through CFN,
the audit record shows `UPSTREAM_INVOCATION_STATE_NOT_CALLED`, and no LLM worker is
invoked.

Use `make demo-financial-verify` for the adapter health check and
`make demo-financial-down` to stop the integrated stack while retaining
volumes.

For the deterministic allow/block proof, use the sibling
[`../agentbridge-sre`](../agentbridge-sre/README.md) demo.

## Current runtime alignment

The demo consumes the shared AgentBridge A2A adapter, mediation core, asynchronous
journal and read-only BFF from this checkout. Controller and bridge
images compile against the CF module pinned in `backend/go.mod`; a sibling CF
source checkout is no longer used as a contract override.

The caller, destination and configured bridge routes use one SLIM 1.4.0 node on
one internal Docker network. `SLIM_URL` configures every participant. The bridge
still uses separate inbound and outbound identities and credentials. This setup
does not prove a SLIM subscription ACL, bypass resistance, authenticated source
binding, or MLS security sign-off.

The CF request is **reference-only**, including the activity trace/span pair
selected by ADR 0036. The Fake CE retrieves the proposed message from OXP and applies a
deterministic demonstration rule. No real semantic CE is available or qualified here.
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

Native MCP ingress still has a separate fixture gate: build
`make integration-images`, then run `make demo-mcp-verify`. The financial demo
now exercises MCP internally, while that gate validates the standalone native
MCP AgentBridge adapter over isolated SLIM networks. Use `make integration-test`
for the PostgreSQL, Envoy and MCP gates, including the composed
Go/Wasm/controller journal path. Those gates disclose CF test doubles and do
not establish production CF/CE or network MLS qualification.
