<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Onboard Python agents with one YAML

Start with two trusted agents in one Python process. The CLI prepares their
identities and starts Envoy. Your application supplies instrumentation,
credentials and a gateway client for each supported call. Use one `ioc.yaml`
per runtime. For native workloads or OpenShell, follow the
[native guide](agent.md).

## Prerequisites

- A running [Cognition Fabric](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/)
  with a CF node (CFN), a Cognition Engine and a test policy you can change.
- Read access to your multi-agent system (MAS) or registered IDs for the MAS,
  agents and model provider. See [automatic registration](#advanced) for new identities.
- An OpenAI-compatible chat completions endpoint. The example makes two
  requests on success. Provider charges may apply.
- Python 3.10+, Docker running Linux containers, Make and a checkout of
  [enforcement-proxy](https://github.com/ioc-project/enforcement-proxy).
  Use the CLI and runtime images from the same revision.

## Installation

In an active Python environment, run these commands from the repository root.
The build prepares Envoy Contrib and the standard sidecar and Wasm installers.

```sh
python3 -m pip install './cli[gateway]' opentelemetry-sdk
make python-runtime-images
```

## Required environment variables

Set these in your shell or secret manager. Envoy must be able to reach
both endpoints. Keep secrets out of URLs and YAML.

| Variable | Value |
| --- | --- |
| `IOC_CF_ENFORCEMENT_ADDRESS` | CFN host and port, for example `cf.example.org:9003`. TLS is the default. |
| `MODEL_URL` | Provider base URL ending in `/v1` |
| `MODEL_NAME` | Model identifier used by your provider |
| `OPENAI_API_KEY` | Test credential for the application |

## Use just the agent names

For an existing instrumented Python process, save this as `ioc.yaml`. Use
the registered MAS name and the complete set of agent names.

```yaml
version: 2
name: radar
runtime: {type: python}
agents: [supervisor, researcher, analyst]
```

Set `IOC_CF_ENFORCEMENT_ADDRESS`, `IOC_CF_MANAGEMENT_URL`, `IOC_CFN_NAME`
and, when authentication is enabled, `IOC_PROXY_CLI_TOKEN`. The default
workspace must already be bound to that online CFN. Set one of
`OPENAI_BASE_URL` or `AI_GATEWAY_BASE_URL` for the provider named `model`,
`MCP_SERVER_URL` for the HTTP MCP server named `tools`, or both a provider
and a server. At least one destination is required. Keep API keys in the
application. Use the explicit destination lists for other names or to
ignore ambient endpoint variables. Providing either list disables inference
for both.

```sh
ioc-proxy-cli plan -f ioc.yaml
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli doctor --live -f ioc.yaml
```

Pass the returned `IOC_PYTHON_CLIENTS` path to the instrumented application.
Add `runtime.command` to use `ioc-proxy-cli run`. Use
`ioc-proxy-cli down -f ioc.yaml` to remove the gateway. Keep the private
installation directory to preserve identity bindings.

Planning is offline. On each `up`, the default `resolve` mode reads CF
management and requires one matching MAS and exact membership. It recognizes
the CLI's registration UUID suffix and checks the MCP transport and URL.
Missing or ambiguous names and changed IDs stop startup. Use this shortcut
only in a workspace whose administrators you trust. For production deployments
with preapproved IDs use the explicit mapping below. Only an explicit
`mas: {mode: register}` requests creation. Neither mode installs a model,
adds instrumentation or changes CE policy.

## Create ioc.yaml

Copy the two-agent configuration and the sample application to a fresh
directory. The Python file stands in for your own instrumented application.

```sh
mkdir my-agents
cp cli/examples/python.yaml my-agents/ioc.yaml
cp cli/examples/plain_agents.py my-agents/
cd my-agents
```

In [ioc.yaml](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/python.yaml),
replace the four `REPLACE_...` values with the registered IDs. Keep the
keys `researcher` and `supervisor` aligned with the application's
`@as_agent` decorators. Choose keys that remain distinct when lowercased.

## Start enforcement

```sh
ioc-proxy-cli up -f ioc.yaml
```

Keep the private `.ioc-proxy-cli` directory. The CLI reuses it for repeat
runs and cleanup. The host application starts separately.

## Verify your integration

```sh
ioc-proxy-cli doctor --live -f ioc.yaml
ioc-proxy-cli run -f ioc.yaml
```

1. Look for `ready: true` and two different agent IDs. Readiness checks
   connectivity. `enforcement_verified` remains false. Verify policy behavior
   independently.
2. Find the printed trace in CF audit. Expect a model call by the researcher
   followed by one by the supervisor, each with a distinct span and matching
   CFN and proxy records.
3. Deny the researcher in your test policy and repeat the `run` command.
   Expect HTTP 403, a blocked record, no upstream request for that span and
   no supervisor call. Restore the test policy.
4. Run `ioc-proxy-cli down -f ioc.yaml` before changing examples or retiring
   the installation.

## Examples

Select a [runnable example](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#python-examples)
and follow its dependency and command instructions.

| Application | Starting point |
| --- | --- |
| Plain Python | [Two decorated functions](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/plain_agents.py) |
| LangChain | [Two runnables](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/langchain_agents.py) |
| LangGraph | [Two graph nodes](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/langgraph_agents.py) |
| Multiple agents in one process | [LangGraph, LangChain and plain Python together](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/app.py) |
| Docker Compose | [Service mapping](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/radar-compose.yaml) and your Compose file |
| Kubernetes | [Deployment mapping](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/radar-kubernetes.yaml) and your existing Deployment |

For container workloads, prepare your application image and check the
[deployment prerequisites](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#containerized-python-workloads).
Your service or Pod launches the application. Use its usual entry point to
exercise the policy after `up`.

## Advanced

- **Existing identities and automatic registration** — Use the registered IDs
  above or configure `mas.mode` as `register` with `IOC_CF_MANAGEMENT_URL` and
  `IOC_PROXY_CLI_TOKEN` when required. Follow the
  [registration instructions](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#automatic-registration).
- **Custom middleware** — Bind trusted entry points and keep an active span per
  request. Use [explicit handoffs](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#authorize-selected-internal-python-calls)
  for local calls that need a decision before execution.
- **Providers and MCP servers** — The cooperative gateway supports buffered
  JSON chat completions and HTTP MCP `tools/call`. Supply `TOOLS_URL` for
  the optional MCP example. Streaming is unsupported.
- **Security model** — Code in one process can access every client identity
  in that process. Direct requests and unwrapped local calls bypass the gateway.
  Isolate untrusted code separately.
- **Troubleshooting** — Check [identity and connectivity diagnostics](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#diagnose-a-problem)
  and compare your results with the [live CF examples](https://github.com/ioc-project/enforcement-proxy/blob/main/scripts/integration/python_cf_live/README.md).
