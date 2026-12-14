# GPT Researcher onboarding assessment

<!-- kind: source -->

## Evidence boundary

Source assessment on 2026-12-14 for [issue #453](https://github.com/ioc-project/enforcement-proxy/issues/453).
After the user-approved scope split, external qualification belongs to deferred Beads
`ioc-scaling-enforcement-proxy-n0km` and its children. #453 now covers the generic
example MAS qualification. This historical assessment does not select GPT Researcher
for integration.
Proxy baseline: `2d14388b4cc948165d05b1d19fc7d63961d58fcf` (fetched main).
Candidate: [GPT Researcher `38bfe6814ef48dd9b8787b5f851a3c18236848ef`](https://github.com/assafelovic/gpt-researcher/tree/38bfe6814ef48dd9b8787b5f851a3c18236848ef).
This assessment inspected source and exercised configuration conversion locally. It did not
start a deployment, register CF identities, call a model/tool, or establish live enforcement.

The upstream Compose backend and its LangGraph `multi_agents` workflow are the assessed
topology. A backend process hosts several logical roles; these are not separately deployed
A2A peers. The basic/detailed report MCP path is considered separately because the web
multi-agent entry point does not forward its MCP arguments. AG2 fallback, Discord, image
generation and alternate providers require separate assessment before inclusion.

The initial assessment scope preserves this application architecture and evaluates process
egress. Internal role-to-role enforcement remains explicitly excluded; this choice does not
establish complete MAS coverage or authorize a deployment.

## Identity inventory

| Component | Existing identity mechanism | Assessment |
|---|---|---|
| Compose `gpt-researcher` backend | One `kind: agent` entry with exact `compose:<project>/service:gpt-researcher` reference and owner-supplied CF `agent_id` | Representable as one workload; project and canonical IDs must come from actual registration |
| Chief editor, research, editor, writer, fact checker, visualizer, publisher and human-review roles | Logical application roles in `multi_agents/agents/orchestrator.py` | Share one process; assigning each a workload ID would misrepresent the topology. Separate authenticated per-role enforcement is not supplied by generic adoption |
| Selected remote MCP server | `kind: mcp_server`, exact adopted service reference, canonical `mcp_server_id` | Existing mapping is reusable for an explicitly selected service. No MCP server is present in upstream Compose; arbitrary user-selected remote URLs have no automatic binding |
| Selected OpenAI-compatible model endpoint | `external_destinations` mapping for `OPENAI_BASE_URL`, distinct provider `agent_id` | Existing provider mapping is reusable; fast/smart/strategic model choices are not separate workload identities |
| `gptr-nextjs` UI | Operator-owned ingress outside the proposed backend enforcement denominator | Its HTTP/WebSocket connection is not an A2A agent protocol |
| Search, scraped sites, embeddings and optional services | No corresponding generic supported-operation mapping established by this assessment | Do not invent agent identities to imply coverage |

The [identity contract](../specs/adapter-setup.md#deployment-identity-input) and
[registration example](../../cli/examples/registration.yaml) already provide the required
schema. No CF IDs were fabricated or registered. Exact adoption inputs remain dependent on
the selected runtime project and endpoint owners.

## Traffic and adaptation matrix

No row below is live-qualified. “Candidate” means an existing adapter can potentially mediate
the declared operation after application instrumentation and physical-path qualification.

| Flow and pinned source path | Current boundary | Concrete adaptation or exclusion |
|---|---|---|
| Internal workflow, `multi_agents/agents/orchestrator.py` | In-process StateGraph nodes; outside Envoy/OpenShell network mediation | Retain explicit exclusion for role-to-role enforcement, or make a separate application architecture decision; do not label these calls A2A |
| MCP client, `gpt_researcher/mcp/client.py` | HTTP/HTTPS URLs convert to `streamable_http`; WebSocket and stdio remain different transports | Select one HTTP service and preserve its canonical destination. This path does not require #452 |
| MCP discovery and tool execution, `gpt_researcher/mcp/research.py` | Tool calls use LangChain wrappers; `tools/call` is a candidate operation | Connect actual app config to the declared `MCP_SERVER_URL`; setting the environment variable alone does not reconfigure GPT Researcher's dynamic `mcp_configs`. Qualify MCP initialization/list/control separately |
| Web multi-agent entry, `backend/server/websocket_manager.py`, `multi_agents/agents/researcher.py` | `multi_agents` branch omits the MCP arguments passed by basic/detailed reports; inner GPTResearcher construction omits them too | Verify and adapt config propagation through this path before claiming the multi-agent report uses the selected MCP server |
| Model calls, `multi_agents/agents/utils/llms.py`, `gpt_researcher/llm_provider/generic/base.py`, `gpt_researcher/mcp/research.py` | Chat Completions candidate; MCP research also invokes a bound LLM directly | Instrument every selected call path, not only the common helper. Pin provider/client/model settings and verify actual wire API and streaming mode |
| Tavily search, `gpt_researcher/retrievers/tavily/tavily_search.py` | Direct HTTP request to search API; not MCP or Chat Completions | Excluded from automatic business mediation. A selected MCP search service could provide a governed tool boundary, but fallback direct search must be disabled or explicitly covered |
| Web/PDF retrieval, `gpt_researcher/scraper/scraper.py` and scraper backends | Requests/session, browser and alternative scraper paths; arbitrary destinations | Not covered by a model or MCP route. A restricted MCP retrieval service is a possible application adaptation; its own egress needs a separate boundary. Default-deny may stop research rather than qualify it |
| Embeddings, optional image generation/context filtering and other providers | Additional possible API calls beyond selected chat operations | Inventory actual enabled settings; disable unused features or qualify each operation separately. `OPENAI_BASE_URL` does not prove embedding coverage |
| UI, report output and telemetry | Ingress, local files and observability traffic | Declare narrowly scoped operational capabilities; no business CF enforcement claim for these flows |

The [compatibility checker](../../cli/README.md#check-application-compatibility) reads
`A2A_HTTP_URLS`, `MCP_SERVER_URL`, `AI_GATEWAY_BASE_URL` and `OPENAI_BASE_URL`.
It does not discover arbitrary Python/client configuration. Its `needs-verification` outcome
cannot validate any of the application obligations above. The upstream Compose file also
contains writable host mounts and a development frontend; it is not a ready OpenShell profile.
No adapter has been selected as a fully compatible deployment on this evidence.

## Activity and evidence assessment

The inspected MCP and model call sites do not establish the CF application-owned evidence
contract. Optional LangSmith/Monocle tracing in `multi_agents/main.py` is not proof of Observe
activity carriers, SCOPE publication, or evidence availability before CF/CE evaluation.

Reuse the existing [example MAS instrumentation](../../demos/applications/example-mas/example_mas/observation.py)
and [enforcement contract](../specs/enforcement-contract.md), subject to dependency compatibility:

- MCP calls need valid per-operation `params._meta.traceparent` and the applicable Observe
  provenance, including pre-call content evidence. Static connection headers cannot substitute
  for per-call evidence or concurrency-safe activity correlation.
- Model requests need the selected supported activity carrier and application evidence;
  instrument both common provider and direct bound-tool model paths.
- Canonical identities come from authenticated workload/destination binding, not user-supplied
  headers or the logical role names.
- Verify missing/malformed references, evidence visibility before decision, concurrent calls,
  and fresh references on recovery. Local logging and post-response spans are insufficient.

No new proxy publisher, policy engine, identity schema or stdio bridge is justified by the
source assessment. Application integration gaps must be resolved before runtime acceptance.

## Reproducible source probe

Check out the pinned candidate revision above. This probe imports only the MCP client module
and exercises its configuration conversion; it does not initialize a client or contact a server:

```sh
python3 - <<'PY'
import importlib.util
spec = importlib.util.spec_from_file_location('probe', 'gpt_researcher/mcp/client.py')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
for config in [
    {'name': 'tools', 'connection_url': 'http://tools:8000/mcp'},
    {'name': 'tools', 'connection_url': 'https://tools.example/mcp'},
    {'name': 'tools', 'connection_url': 'wss://tools.example/mcp'},
    {'name': 'tools', 'command': 'python', 'args': ['server.py']},
]:
    print(module.MCPClientManager([config]).convert_configs_to_langchain_format())
PY
```

Observed transports in order: `streamable_http`, `streamable_http`, `websocket`, `stdio`.
This establishes the local conversion branch only, not LangChain dependency compatibility,
authentication, on-wire MCP behavior, activity propagation or successful tool execution.

## Generic CLI static experiment

The pinned upstream `docker-compose.yml` was rendered with `docker compose config --format json`
under project `gptr-qualification`, without accessing the daemon or starting services. No API
keys were supplied. `OPENAI_BASE_URL=https://model.example/v1` was an explicit synthetic input
for testing provider discovery, not an endpoint selected for deployment. Other application
variables were unset. The checkout had no `.env` file.

Registration-mode input (no CF registration request is made by compatibility):

```yaml
name: gptr-qualification
agents:
  - key: researcher
    name: GPT Researcher backend
    workload_ref: compose:gptr-qualification/service:gpt-researcher
providers:
  - key: model
    name: Selected model provider
    setting: OPENAI_BASE_URL
```

The setup input used `schema_version: 1`, `name: gptr-qualification`,
`infra: docker-compose`, `platform.mode: external`, `mas.mode: register`, the registration
file above, `ce.mode: none`, `proxy.project: gptr-qualification` and
`proxy.application_files` pointing at the complete rendered Compose JSON. Each adapter was
checked through the existing `Setup(Config(...)).run('compatibility')` interface.

| Adapter | Observed result | Meaning |
|---|---|---|
| Envoy | `needs-verification` | Only `OPENAI_BASE_URL` / `llm` / `chat/completions` discovered. Readiness, activity metadata, decision evidence, runtime qualification and client TLS remain unknown |
| OpenShell | `blocked` | `openshell_runtime_settings` and `openshell_ports`; the upstream mounts and unspecific published address need adaptation. Readiness, metadata, evidence and runtime remain unknown |

Neither result establishes working model traffic, MCP discovery, internal-call coverage or
containment. In particular the Envoy result with a synthetic HTTPS provider does not prove
that the application's TLS traffic is visible to the adapter.

The existing CLI compatibility suite passed: 32 tests, using
`PYTHONPATH=cli/src python -m unittest discover -s cli/tests -p test_compatibility.py -q`
in a temporary environment with the CLI's declared PyYAML/questionary dependencies. The
initial system-Python attempt could not import PyYAML; no application tests or live suite ran.

## Runtime acceptance boundary

The real run must record exact application/proxy/dependency revisions, effective configuration,
selected adapter, canonical identities and admitted physical paths. Use real CF/CE and SCOPE,
independent tool/provider execution observations and independent CFN audit readback.

| Case | Required observation |
|---|---|
| Allow | Intended selected tool/model operation executes; exact identities and activity correlate across evidence, CF decision and audit |
| Deny | Independent destination observation shows zero execution for the denied operation; application error/fallback behavior cannot silently bypass the boundary |
| CF failure | Fail-closed selected call has zero destination execution; distinguish decision failure from audit delivery failure |
| Recovery | Fresh operation succeeds with fresh activity correlation and expected audit; do not infer replay or exactly-once behavior |
| Missing metadata, concurrency and bypass | Invalid metadata is rejected; concurrent activities do not cross-bind; direct/provider/search escape paths are excluded or physically blocked with observed effects |

Existing stacks were not changed. A selected isolated deployment and its application adaptations
are still required; no row of the live acceptance matrix was executed by this assessment.
