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

The adapter and relay are protocol adapters only. They do not classify the
prompt, decide allow/block, or call CFN. The AgentBridge is the enforcement
point: it terminates the inbound SLIM A2A session, asks the real CFN API for a
disposition, records audit evidence, and opens the outbound path only when CF
allows it.

`../shared/fake-ce/` is a deterministic CASA-shaped substitute used only for
the OpenMic local exception while GATs are unavailable. It is not a claim of
GAT support. MCP, MasLab, Envoy, sidecars and WASM are intentionally outside
this agent/A2A demo.

## Prerequisites

The repository needs these sibling checkouts:

- `../ioc-scale-cf-deployment` with its normal `.env` configuration;
- `../ioc-scale-cfn-svc`;
- `../ioc-scaling-enforcement-proxy-slimshadi`.

Create a local demo configuration; it is ignored by Git:

```sh
cp demos/financial-assistant/.env.example demos/financial-assistant/.env
```

Set `LLM_API_BASE`, `LLM_API_KEY` and `LLM_MODEL_ID` in that file. They are
required only because this demo uses the real Financial Assistant workers.
Do not commit the `.env` file.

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

The adapter marks this explicit demo scenario with `demo.policy_target` set to
`beneficiary-agent`, using the same metadata contract as the SRE demo. The
Fake CE returns `BLOCK` through CFN, the audit record
shows `UPSTREAM_INVOCATION_STATE_NOT_CALLED`, and no LLM worker is invoked.

Use `make demo-financial-verify` for the adapter health check and
`make demo-financial-down` to stop the integrated stack while retaining
volumes.

For the deterministic allow/block proof, use the sibling
[`../agentbridge-sre`](../agentbridge-sre/README.md) demo.
