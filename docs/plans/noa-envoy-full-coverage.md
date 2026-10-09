# NOA Envoy Full Coverage Implementation Plan

> For agentic workers: use `superpowers:executing-plans` inline, with red/green tests
> and Beads issue `goak` as the durable progress ledger. Rafael explicitly requested
> immediate implementation twice; do not insert additional design-approval rounds.

**Goal:** Govern every supported NOA A2A, MCP and LLM request through Envoy.

**Architecture:** Extend the existing Go bridges and operator route configuration.
The trusted sample overlay publishes held request evidence and constructs
agent-specific MCP/LLM clients. Envoy retains the shared CF enforcement core.

**Tech stack:** Go, Python/httpx/LangChain/MCP, Envoy Go/Wasm, Docker Compose,
existing CF/OXP APIs and PostgreSQL audit journal.

**Spec:** [NOA full coverage](../specs/noa-envoy-full-coverage.md).

## Global Constraints

- Preserve upstream agent business logic, tools/data, SHADi coverage and commands.
- No changes or pushes in sibling repositories; no code commit/push without authorization.
- Work on `feat/noa-envoy-full-coverage`, not `main`.
- Use existing Compose names and preserve database volumes.
- Source identities are operator-bound, never derived from arbitrary user headers.
- Publish exact bounded JSON activity before dispatch; CF remains references only.
- Do not proxy arbitrary destinations, CONNECT, redirect credentials or silently bypass a denial.
- The combined Python runtime and its client configuration remain trusted.

## Review Focus

1. MCP session headers and SSE cancellation must survive the gateway.
2. Concurrent specialists must not inherit another agent's certificate or activity.
3. Unknown routes/methods and oversized bodies must not reach an upstream.
4. API credentials must not enter captures, exports, errors or logs.
5. A denied nested call must increment neither the MCP tool nor LLM upstream counter.

## Task 1: All specialist A2A routes

**Files:** `demos/shared/hostipc/cmd/envoy-bridge/main.go`, its existing tests;
`demos/docker-compose/noa/app/sample-overlay/src/noa_trip_planner/{settings.py,application_runtime.py,a2a/messenger.py}`;
`demos/docker-compose/noa/app/sample-overlay/tests/test_all_delegations.py`;
`demos/docker-compose/financial-assistant/envoy/setup.py`;
`demos/docker-compose/noa/compose/compose.envoy.yaml`.

**Interfaces:** Sender destinations select a static map of registered Envoy URLs;
each receiver selects its own private executor socket. Add `a2a_enforce_all`
and `a2a_execution_directory` settings; `a2a_enforce_schedule` stays compatible.

- [ ] Add route-selection tests covering three destinations, unknown destination
  rejection and unchanged schedule-only defaults; run the tests and observe failure.
- [ ] Add `--destination` for individual sender instances and generalize static
  dispatch configuration without accepting caller-supplied URLs. Test by calling
  the real framed socket handler and observing an independent downstream counter.
- [ ] In all-coverage mode, construct one `ProposalPublisher` per destination and
  register private execution sockets for all specialists. Do not register their
  direct SLIM handlers. Preserve SHADi's single schedule publisher and behavior.
- [ ] Generate three authenticated routes and receivers in the Envoy overlay.
- [ ] Run `cd demos/shared/hostipc && go test -race ./...` and the NOA overlay tests
  via the existing `make demo name=noa action=test` disposable-container target.

## Task 2: Agent-scoped MCP and LLM HTTP gateways

**Files:** new `demos/shared/hostipc/egress.go`, `egress_test.go` and
`cmd/envoy-egress/main.go`; existing hostipc Dockerfile;
new overlay `src/noa_trip_planner/envoy_clients.py` and
`tests/test_envoy_clients.py`; existing overlay application runtime, settings,
base agent and a new overlay of upstream moderator agent.

**Interfaces:** `EgressConfig{Endpoint, Credentials, UpstreamPath string}` and
`NewEgressHandler(EgressConfig) (http.Handler,error)` provide a fixed authenticated
upstream, raw body forwarding and an allow-listed header/session contract.
`ActivityTransport(httpx.AsyncBaseTransport)` publishes raw JSON then sets the
activity traceparent without mutating the upstream JSON body. Per-agent clients
select operator-owned local gateway endpoints, never provider URLs.

- [ ] Write transport tests using a real local HTTP capture server and in-memory
  span exporter: raw-byte identity, denied/no upstream, correct agent identity,
  concurrent sources, OXP error, retries and cancellation. Observe them fail.
- [ ] Add `ProposalPublisher.publish_http(body: bytes, protocol: str, parent: str)
  -> dict[str,str]` that records exact JSON bytes, SHA256 and source/destination,
  exports synchronously and requires OXP visibility before returning.
- [ ] Implement fixed-endpoint Go HTTP egress with mTLS, redirects disabled,
  65,536-byte JSON request bound and forwarded MCP session/content headers.
  Stream response bytes with cancellation; never aggregate an unbounded SSE.
- [ ] Validate MCP JSON-RPC frames, explicitly route control-plane initialize,
  discovery and notifications, reject unsupported batches/methods, mediate every
  tool invocation. Keep control traffic visible without labeling it tool execution.
- [ ] Construct MCP providers and LLM clients per agent in Envoy mode. Preserve
  existing direct clients only for SHADi mode. No environment mutation per task.
- [ ] Keep provider API keys at the trusted gateway; never forward caller-supplied
  credentials or identity headers. Upstream provider TLS uses verified hostname.
- [ ] Run Go gateway tests and complete NOA overlay tests; expected: all green.

## Task 3: Route catalog and network enforcement

**Files:** existing Envoy setup generator, NOA Envoy Compose overlay, launcher
`scripts/demos/demo.sh`, `tests/test_demo_compose.py`, `tests/test_demo_launcher.py`.

**Interfaces:** Static route catalog identifies source agent, destination, protocol,
item kind, upstream path/cluster and mTLS identity. A2A uses `l9_message`, MCP
tool invocation uses `tool_call`; LLM uses `l9_message`. Preserve registered extras.

- [ ] Write configuration tests for source mismatch, unknown paths, upstream
  cluster mismatch, TLS/SNI validation and absent credentials; observe failures.
- [ ] Add each specialist's MCP route and four agent LLM routes. Forward native
  JSON without an A2A envelope or unrecognized provider fields. Reuse the existing
  filter's transport traceparent as the published HTTP activity reference.
- [ ] Keep MCP/executors on an internal upstream network; applications have no
  direct upstream/provider network. Only Envoy and designated gateways can reach
  their configured dependencies. Keep OXP/OTLP publication reachability explicit.
- [ ] Generate only required identities/config and allow-listed paths. Unknown
  route returns denial, never an unfiltered catch-all upstream route.
- [ ] Validate rendered Compose and actual Envoy bootstrap, then run existing
  Financial/SRE configuration regressions to prevent shared-generator breakage.

## Task 4: Actual-service qualification and documentation

**Files:** NOA `verification/verify.py`, `verify_fail_closed.py`, overlay API/stats,
new `verification/verify_full_coverage.py`, NOA README and shared coverage docs.

**Interfaces:** Independent per-destination executor counts and observed MCP/LLM
upstream invocation evidence; results stored under ignored `integration-results/noa`.
Existing schedule-only SHADi qualifiers keep their expectations.

- [ ] Test controlled allow/block for each A2A destination, each MCP tool family
  and all four LLM sources. Compare counters before/after, exact OXP activity
  bytes/IDs and applied audit outcomes; assert denial produces zero invocations.
- [ ] Qualify supported MCP initialize/session/notification/SSE behavior with the
  real sample MCP server; validate LLM tool-calling responses against the real gateway.
- [ ] Inject isolated OXP, CF and Envoy outages and restore healthy configuration
  without deleting shared data; verify zero protected upstream invocations.
- [ ] Probe direct executor/MCP/provider paths from the application network and
  prove they cannot bypass Envoy. State trusted-runtime limitations accurately.
- [ ] Run a real moderator prompt involving itinerary, schedule and concierge,
  with MCP and LLM decisions visible in Explorer. Do not infer all-tools execution
  merely from agents being instantiated; retain actual invocation evidence.
- [ ] Run `make test`, `make demo-test`, relevant Envoy ABI/integration gates and
  both NOA adapters' verify/fail-closed targets. Report any failure by name.
- [ ] Update docs with qualified coverage only; self-review if no independent
  reviewer tool exists. No commit, push or merge in this request.
