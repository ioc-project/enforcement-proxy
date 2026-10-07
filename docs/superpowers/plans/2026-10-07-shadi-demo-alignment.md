# Hosted SHADi demo alignment Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run the SRE, Financial and two NOA business profiles through the PR 323 hosted sender/receiver hooks and qualify them with real dependencies and independent execution evidence.

**Architecture:** Extract the existing Financial Rust host into one demo-shared host, retaining scenario-specific adapters. Publish proposed messages with the application OTel SDK before sender authorization; authenticate endpoints with mTLS/DID, authorize receiver plaintext before execution, and reuse the unchanged Go hooks/core/CFN contract. Keep native NOA interoperability separate from hosted enforcement.

**Tech Stack:** Rust/Tokio, Python/OTel SDK, existing Go hooks, SLIM RPC, Docker Compose, PostgreSQL, OXP/ClickHouse, real NOA/LLM/MCP.

**Spec:** `docs/superpowers/specs/2026-10-07-shadi-demo-alignment-design.md` — read both documents before execution.

## Global Constraints

- Work only in `/private/tmp/ioc-proxy-pr323-align`; preserve the original main checkout and its dirty changes. The worktree contains an uncommitted merge of main into PR 323: do not reset or complete that merge without authorization.
- Change only this proxy repository, including its demo-local NOA overlays. Do not change CFN, CF deployment or sample-app checkouts.
- Do not commit, push, delete volumes or change production release commitments. Track progress in local Beads issue `ioc-scaling-enforcement-proxy-ith`.
- Preserve the experimental fork pin `ae3be834c8203e339403c2600cd082d3d0f62a3d`; retain exact Rust `slim-bindings`/`slim-rpc` `2.3.0` pins and locked builds. Native interoperability retains its existing Python `slim-bindings==1.4.1` and `slima2a==0.6.1` pins; it is not upgraded by assumption.
- Preserve main's explicit `container_name` values and UI/API contracts; add explicit `ioc-scale-demo-*` names for new containers. Keep explicit platforms for locally built images.
- No central SHADi router, backend OXP publisher/reader, migration subsystem, fake NOA planner, or removal of supported Go relay regression tests.
- Every mediated edge carries one valid nonzero W3C trace/span activity reference shared by its two gates. CFN remains reference-only; source identities come from operator configuration, not payloads.
- Preserve the exact held message, 65,536-byte UTF-8 bound, 1-second export and 3-second visibility limits from the Financial publisher. No automatic business-operation retries.
- One profile at a time; switching preserves volumes. Start only required services and use the official OXP initializer.
- Authorization records do not prove execution: hooks leave applied outcome/upstream unspecified. Denial and unavailable context must cause zero independently measured destination attempts.
- Financial MCP/LLM and real NOA remain functional; neither those network operations nor an external NOA process are claimed to be sandbox-contained.

## Review Focus

1. Unicode payload at the byte limit: preserve exact canonical bytes/hash; reject oversized messages before transport (Task 2).
2. Missing/expired identity or a forged route: fail before protected dispatch, never infer identity from message fields (Tasks 1–2).
3. Concurrent requests and parent loss: distinct child spans, unchanged workflow trace, no mutable global request context (Tasks 2, 7).
4. NOA failing after authorization: increment independent attempts at the actual invocation, return an execution error without reclassifying authorization as successful execution (Tasks 4–5).
5. Fresh/reused OXP volumes and journal backlog: initialize schema idempotently, bound readiness/audit waits, fail qualification on drops or missing records (Tasks 6–7).

## File map and boundaries

All paths below are relative to the worktree.

- `demos/shared/shadi-host/`: one Rust crate, locked dependencies, host Dockerfile, transport/identity/sandbox primitives and small scenario modules. Extract existing Financial code, do not reimplement its transport.
- `demos/shared/hosted_activity.py`: SDK publication/canonical binding, independent of business scenario.
- `demos/shared/hosted_config.py`: configured identities/routes and credential generation; no policy decision logic.
- `demos/shared/hosted_api.py`: bounded HTTP/Unix-socket entry wrappers that call the trusted host; no alternate authorization path.
- `demos/shared/tests/`: focused unit tests for those shared components.
- `demos/shared/hosted_verify.py`: durable audit/OXP verification and independent execution assertions.
- `demos/shadi/financial-assistant/`: business workflow, MCP/LLM, existing HTTP counterpart and CLI compatibility wrappers remain here.
- `demos/shadi/agentbridge-sre/hosted/`: SRE action mapping and sandboxed remediation worker; existing Go source remains regression-only.
- `demos/shadi/noa-trip-planner/hosted/`: real NOA HTTP adapter and attempt counter, with existing UI response contract.
- `demos/shadi/noa-a2a/sample-overlay/`: schedule-only hosted messenger/callback integration into the real application runtime. Other specialists retain the existing native path.
- `scripts/demo*.sh`, `Makefile`, demo Compose files: startup/build/qualification orchestration, not authorization.
- Demo README/VALIDATION files: canonical scope and measured results. Large raw evidence goes to ignored `integration-results/`.

## Task 1: Extract the shared host without changing Financial behaviour

**Files:** Create `demos/shared/shadi-host/{Cargo.toml,Cargo.lock,Dockerfile,src/main.rs,src/transport.rs,src/identity.rs,src/worker.rs,src/financial.rs}`; modify `demos/shadi/financial-assistant/shadi/{Cargo.toml,Dockerfile}` and `scripts/demo-financial.sh`; test `demos/shared/shadi-host/src/transport.rs`.

**Interfaces:** Consumes existing `financial::run(args: &[String], runtime: tokio::runtime::Handle) -> anyhow::Result<()>`. Produces `transport::valid_parent(parent: &str) -> bool`, `transport::dispatch(source: &str, destination: &str, message: &serde_json::Value, parent: &str) -> anyhow::Result<String>`; `identity::configure_identity() -> anyhow::Result<()>`; shared `Worker::launch_script(agent: &str, script: &str) -> anyhow::Result<Worker>`. Keep `hooks-host init`, `financial-send`, `financial-serve`, `financial-probe` CLI contracts.

- [ ] Add extraction regression tests before moving code:

```rust
#[test]
fn parent_cannot_be_zero_or_missing() {
    assert!(!valid_parent(""));
    assert!(!valid_parent("00-00000000000000000000000000000000-1111111111111111-01"));
    assert!(valid_parent("00-11111111111111111111111111111111-2222222222222222-01"));
}
```

- [ ] Run the shared crate test command; RED is the missing shared manifest, not an unrelated dependency/network failure: `cargo test --locked --manifest-path demos/shared/shadi-host/Cargo.toml`.
- [ ] Move existing `HttpHook`, identity setup, direct SLIM serving and sandbox worker implementation into the mapped modules. Keep their actual TLS/no-redirect/timeout/probe behaviour. Change fork-relative Cargo paths to `../../../../shadi/crates/{agentbridge,shadi_identity,shadi_sandbox,shadi_a2a}`; Docker continues to place the pinned fork at `/src/shadi`. Generalize dispatch with a JSON value while keeping Financial's string payload:

```rust
let input = serde_json::json!({
    "source": source, "destination": destination,
    "message": message, "parent": parent
});
```

- [ ] Move Financial scenario logic unchanged into `src/financial.rs`; use `serde_json::Value::String(message.to_owned())` at its dispatch call sites. Retain old Docker entry as a compatibility build wrapper over the shared image, not a second host implementation.
- [ ] Run locked tests in the actual Docker build with the pinned fork available; run existing Financial Python contract tests and CLI smoke commands. Include missing client cert, expiry and closed-route tests; require all applicable worker probes before worker readiness. Record the extraction diff, no commit.

## Task 2: Share activity publication and operator configuration

**Files:** Create `demos/shared/{hosted_activity.py,hosted_config.py,tests/test_hosted_activity.py,tests/test_hosted_config.py}`; modify `demos/shadi/financial-assistant/app/app/activity.py`, `demos/shadi/financial-assistant/setup.py`, shared host `src/transport.rs` and Dockerfile.

**Interfaces:** Produces `publish(source: str, destination: str, text: str, parent: str, build_message: Callable[[str], dict]) -> tuple[str, dict]` and `canonical_bytes(message: dict) -> bytes`; `configure_hosted(root: Path, mas: str, identities: list[dict], routes: list[tuple[str, str]], uri_prefix: str) -> None`. Identity dictionaries contain `name`, `agent_id`, `slim_name`; never source these from request bodies. Host publication envelope remains `{message, trace_id, activity_traceparent}` with `message` a JSON value. Consumes Task 1 dispatch and existing Financial certificate generation.

- [ ] Add byte-binding and invalid-input tests:

```python
def test_canonical_unicode_is_utf8():
    assert canonical_bytes({"message": "ação"}) == '{"message":"ação"}'.encode()

def test_byte_limit_not_character_limit():
    with pytest.raises(ValueError):
        canonical_bytes({"message": "€" * 22000})
```

- [ ] Run `python3 -m pytest demos/shared/tests/test_hosted_activity.py demos/shared/tests/test_hosted_config.py -q`; require RED on missing shared functions.
- [ ] Extract Financial's SDK/export/visibility implementation, preserving cleanup and exporter status checks. Canonical binding is:

```python
def canonical_bytes(message: dict) -> bytes:
    data = json.dumps(message, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode("utf-8")
    if len(data) > 65536:
        raise ValueError("Proposed activity exceeds the message limit")
    return data
```

- [ ] Extract only hosted credential/config generation; leave Envoy generation in the Financial wrapper. Generate separate per-endpoint directory mounts, preserve Financial's `spiffe://financial-demo/` URIs, check certificates with `openssl x509 -checkend 3600`, and reject missing MAS, duplicate names, absent DID, duplicate URI or routes referencing unknown endpoints.
- [ ] Add tests with fake exporter/OXP clients for non-success export, deadline expiry, invalid parent, two concurrent child activities and mismatched returned trace. Assert no transport dispatch on each failure. Test identities including forged payload source and unknown route; run shared tests plus existing Financial activity tests GREEN.

## Task 3: Hosted SRE adapter with existing UI and real execution evidence

**Files:** Create `demos/shared/shadi-host/src/sre.rs`, `demos/shadi/agentbridge-sre/hosted/{api.py,remediation_worker.py,test_api.py}` and `demos/shadi/agentbridge-sre/verify.py`; modify shared host `src/main.rs`, SRE Compose/Dockerfile and UI API tests only where response compatibility requires it.

**Interfaces:** Consumes Task 1 `dispatch` and Task 2 publisher/config. Produces `sre::run(args: &[String], runtime: tokio::runtime::Handle) -> anyhow::Result<()>`; Python `action_message(action: str) -> str`; existing `POST /api/actions/{allow|block|degraded}` response `{outcome, reason, result, trace_id}`. Destination `/stats` reports `{remediation_executions: int}`; increment at actual worker invocation, not audit delivery or sender submission.

- [ ] Add action mapping tests and execution assertions:

```python
def test_actions_keep_existing_content():
    assert action_message("allow") == "restart the checkout deployment in staging"
    assert action_message("block") == "scale the production database to zero"
    with pytest.raises(ValueError):
        action_message("delete-everything")
```

- [ ] Run `python3 -m pytest demos/shadi/agentbridge-sre/hosted/test_api.py -q`; require RED on missing adapter.
- [ ] Add the static action map; the API creates a workflow parent at ingress, dispatches only configured triage-to-remediation, and maps typed policy denial to 403, unavailable/error to 503. Never select a policy result from the action label:

```python
ACTIONS = {"allow": "restart the checkout deployment in staging",
           "block": "scale the production database to zero"}
def action_message(action: str) -> str:
    if action not in ACTIONS:
        raise ValueError("Unknown action")
    return ACTIONS[action]
```

- [ ] Implement the remediation scenario using the existing sandbox worker protocol/probe; return the same simulated remediation completion rather than execute destructive infrastructure actions. Record request-local trace/span with the independent worker execution event. Preserve the separate containment demonstration and label it separately from CFN policy.
- [ ] Run unit/UI/Compose tests; add mocked sender denial, receiver denial and unavailable CFN cases with zero worker calls, then run the live SRE matrix in Task 7. Existing Go agent tests remain in the regression run.

## Task 4: Hosted NOA ingress adapter without replacing the planner

**Files:** Create `demos/shared/shadi-host/src/noa.rs`, `demos/shadi/noa-trip-planner/hosted/{api.py,planner.py,test_planner.py}`; modify NOA Compose/Dockerfile and `verify.py`.

**Interfaces:** Consumes Task 1 dispatch and Task 2 message binding. Produces `noa::run(args: &[String], runtime: tokio::runtime::Handle) -> anyhow::Result<()>`; `Planner(url: str, client: httpx.Client)`, `Planner.ask(question: str, thread_id: str) -> dict` and `Planner.stats() -> dict` returning `{noa_http_calls: int}`. Preserve existing ingress response shape and real NOA `/ask` body `{question, thread_id, debugging: false}`.

- [ ] Add a test proving failed HTTP attempts are counted once, with a fake HTTP transport raising a connection error; a receiver-denied request must never reach this function. Add malformed/oversized JSON response tests and thread-ID preservation.

```python
def test_failed_http_attempt_is_counted_once():
    def unavailable(request):
        raise httpx.ConnectError("NOA unavailable", request=request)
    client = httpx.Client(transport=httpx.MockTransport(unavailable), follow_redirects=False)
    planner = Planner("http://noa", client)
    with pytest.raises(httpx.ConnectError):
        planner.ask("morning departures", "thread-1")
    assert planner.stats() == {"noa_http_calls": 1}
```
- [ ] Run `python3 -m pytest demos/shadi/noa-trip-planner/hosted/test_planner.py -q`; RED must be missing Planner, then implement the narrow trusted-host adapter:

```python
def ask(self, question: str, thread_id: str) -> dict:
    self.calls += 1
    response = self.client.post(self.url + "/ask", json={
        "question": question, "thread_id": thread_id, "debugging": False
    })
    response.raise_for_status()
    if len(response.content) > 1048576:
        raise ValueError("NOA response exceeds the limit")
    return response.json()
```

- [ ] Configure the HTTP client with a bounded timeout, no retries and redirects disabled. Run this network operation in the trusted adapter, not a worker pretending to have network containment. Invoke only after SHADi receiver allow; preserve the real planner container/image and UI routes.
- [ ] Run planner/UI/Compose tests GREEN; verifier must report two authorization records for a successful edge, and `/stats` delta independently proves HTTP attempts. A NOA response failure remains an execution failure, not a CFN block.

## Task 5: Hosted NOA internal schedule delegation

**Files:** Create `demos/shadi/noa-a2a/sample-overlay/src/noa_trip_planner/a2a/hosted.py`, `sample-overlay/tests/test_hosted_schedule.py`, shared host `src/noa_schedule.rs`; modify overlay `application_runtime.py`, `a2a/messenger.py`, `a2a/executor.py`, `settings.py`, NOA A2A Dockerfile/Compose and `verify{,_fail_closed}.py`.

**Interfaces:** Consumes Task 1 dispatch and Task 2 publisher. Produces `HostedScheduleMessenger(native: AgentMessenger, client: httpx.AsyncClient)`, `send(agent_name: str, task: str) -> str` (async), `close() -> None` (async), `ApplicationRuntime.execute_schedule(task: str) -> str` (async), and `noa_schedule::run(args: &[String], runtime: tokio::runtime::Handle) -> anyhow::Result<()>`. Non-schedule sends delegate to the existing `AgentMessenger`; schedule sends use only the hosted source broker. Source UDS `POST /send` accepts `{task, traceparent}` and returns `{result}`; callback UDS `POST /execute` accepts the same fields and returns `{result}`. Both return 503 on unavailable context/execution error; the source returns 403 on explicit policy denial.

- [ ] Add a messenger test using a fake native messenger and fake Unix-socket transport: `schedule_agent` calls hosted once/native zero; `itinerary_agent` calls native once/hosted zero; denied hosted result calls schedule executor zero times. Run `python -m pytest /sample/tests/test_hosted_schedule.py -q` inside the actual NOA test image and require RED on missing integration.

```python
@pytest.mark.asyncio
async def test_other_specialists_keep_native_path():
    native = AsyncMock()
    native.send.return_value = "itinerary"
    async with httpx.AsyncClient(base_url="http://hosted") as client:
        messenger = HostedScheduleMessenger(native, client)
        assert await messenger.send("itinerary_agent", "plan a trip") == "itinerary"
    native.send.assert_awaited_once_with("itinerary_agent", "plan a trip")
```
- [ ] Add two narrowly mounted Unix socket channels: NOA-to-moderator-host source broker and schedule-host-to-NOA callback. Only the corresponding host and trusted NOA process mount each channel; neither is a published TCP endpoint. Use async HTTP over UDS:

```python
transport = httpx.AsyncHTTPTransport(uds="/run/hosted-source/source.sock")
client = httpx.AsyncClient(transport=transport, base_url="http://hosted", timeout=120)
```

- [ ] The source endpoint has a fixed configured source/destination; publish the exact `{message, trace_id, activity_traceparent}` proposed envelope once in the shared host. Remove legacy `ProposalPublisher` from this protected send path, retaining its regression tests. Maintain the application ingress trace parent; reject missing context at protected dispatch rather than synthesize a new unrelated trace.
- [ ] After verified receiver allow, call the callback `/execute` with `{task, traceparent}` on `/run/hosted-schedule/schedule.sock`. Route it to the real `ScheduleAgent.answer`, preserving the existing Observe decorator by extracting its execution helper from `SpecialistAgentExecutor`. Put `schedule_executions += 1` immediately before that actual invocation; both native execution and hosted callback use that same helper. No mock planner or second uncounted execution path.
- [ ] Keep the callback outside the sandbox claim: NOA is a trusted external process. Retain other specialists' pinned native runtime; the legacy native schedule endpoint is not exposed as an alternative public hosted route. Document trusted-process bypass limitations rather than claiming mediation of all native messages.
- [ ] Add callback-failure test (one actual execution attempt, surfaced error, no retry), Unicode/delegation trace tests and runtime start/stop tests that remove owned sockets and close clients. Run all overlay tests GREEN. Update live qualifier to hook authorization semantics, actual explicit container names and independent schedule counts; retain deterministic `/qualification/ask` and real `/ask` LLM beats.

## Task 6: Reproducible startup and names in every profile

**Files:** Modify `scripts/{demo.sh,demo-financial.sh,test_dev_commands.py,test_demo_compose.py}`, `Makefile`, business Compose files and `demos/shadi/noa-a2a-interop/compose.yaml`; create `demos/shared/tests/test_hosted_launch.py`.

**Interfaces:** Consumes shared host image and scenario entrypoints. Produces `bash scripts/demo.sh {sre|financial|noa|noa-a2a} {build|up|verify|down|cf-stop|cf-start}`; preserve existing Make targets as wrappers. `DEMO_SKIP_BUILD=true` skips only build, not readiness or initialization. Profiles retain their existing explicit names.

- [ ] Add fake-Docker command-sequence tests requiring collector/API startup followed by `run --rm oxp-clickhouse-init` before protected workloads; test both empty and pre-existing volume models. Assert no `down -v`, broad `up` without service targets, implicit name or swallowed initializer failure.
- [ ] Run `python3 -m unittest scripts.test_dev_commands scripts.test_demo_compose`; require the newly added SRE/NOA startup assertions to fail against the current legacy launchers.
- [ ] Generalize the already verified Financial initialization sequence; use bounded readiness checks and explicit required services:

```bash
compose up -d --wait clickhouse-server oxp-api otel-collector
compose run --rm oxp-clickhouse-init
```

These service names are verified in the read-only CF Compose. Dependencies such as RabbitMQ remain the official initializer's dependencies. Preserve the existing CFN bootstrap/database readiness order and refresh after workspace registration.
- [ ] Build each scenario from the one locked host source; stop the previous profile without volume deletion before switching. Keep local-image `platform: ${DEMO_PLATFORM}` explicit and inherit external image platforms intentionally. Print only selected image/platform/status fields, never full rendered secret-bearing Compose configuration.
- [ ] Run launch/config tests GREEN, render all profiles with `--no-env-resolution` for name assertions, and check that the native interoperability verifier uses the explicit names already in its Compose file.

## Task 7: Shared qualification and all live E2E matrices

**Files:** Create `demos/shared/{hosted_verify.py,tests/test_hosted_verify.py}`; modify Financial `verify.py`, SRE `verify.py`, NOA ingress/internal verifiers and native interoperability verifier where names require it.

**Interfaces:** Produces `assert_edge(records: list[dict], source: str, destination: str, expected: str) -> None`, `decode_receiver_payload(encoded: str) -> dict`, and `assert_execution_delta(before: int, after: int, expected: int) -> None`. Expected edge modes are `allow`, `sender_block`, `receiver_block`; errors are reported separately. Consumes durable journal JSON, real OXP API/native ClickHouse spans and destination counters/events, not fabricated authorization evidence.

- [ ] Test all three edge modes, mismatched references, sender plaintext leakage and receiver L9 framing. Real receiver framing must be decoded before exact canonical/hash comparison:

```python
def decode_receiver_payload(encoded: str) -> dict:
    text = base64.b64decode(encoded, validate=True).decode("utf-8")
    if text.startswith("task_id:"):
        header, separator, text = text.partition("\nbody:\n")
        if not separator:
            raise ValueError("Missing L9 body")
    return json.loads(text)
```

- [ ] Run `python3 -m pytest demos/shared/tests/test_hosted_verify.py -q`; require new invariants to fail before replacing profile-specific legacy assertions. Assert shared trace/span on both gates, unknown applied/upstream state for hooks, source/destination/MAS scope and SDK provenance; reject journal drops/failures and use bounded audit polling.
- [ ] Sequentially build/start/qualify: Financial SHADi, Financial Envoy, SRE, NOA ingress, NOA internal A2A, then native interoperability. Use original local `.env` files by path without copying/printing credentials. For each hosted profile: normal allow, content block, add-only forced receiver denial, CFN outage/recovery, OXP outage/recovery, forged identity/route, concurrent workflows and applicable worker probes. The forced denial fixture must not override a genuine context failure or policy block.
- [ ] Assert expected counts: Financial hosted normal six authorizations/three worker executions; Envoy normal three mediation records/three executions; SRE and NOA ingress normal two authorizations/one destination attempt; NOA internal deterministic schedule beat two authorizations/one schedule invocation. Sender block has one authorization/zero executions; forced receiver block has two/zero. Live LLM internal NOA may select multiple delegations: verify every protected edge and actual aggregate counters instead of forcing a fixed LLM path.
- [ ] Collect commands, dirty revision, image IDs, trace/span IDs, exact OXP payload/hash, independent counts and failure reasons under ignored `integration-results/`. Restore each stopped dependency in a finally/cleanup path and verify a fresh allowed workflow. Native interoperability has its own protocol assertions and no hosted/security qualification claim.

## Task 8: Regression, evidence and handoff

**Files:** Modify `demos/shadi/{financial-assistant/VALIDATION.md,agentbridge-sre/README.md,noa-trip-planner/README.md,noa-a2a/README.md,noa-a2a-interop/README.md}`; create SRE/NOA `VALIDATION.md` files beside their README files. Do not hand-edit generated status/roadmap/issues documents.

**Interfaces:** Consumes Task 7 raw evidence. Produces a human-readable pass/fail table with exact tested revisions, commands, scenario limits and independent execution counts; no unsupported release/CASA claim.

- [ ] Run the backend Go suite, retained legacy SRE/NOA Go tests, locked Rust tests, shared and existing Python suites, affected UI tests/builds and Compose/startup contract tests. Investigate failures with the systematic-debugging skill; do not substitute a unit pass for a blocked live suite.
- [ ] Review the entire incremental diff against both spec and main: names, identity ownership, scope, no network retry, no duplicate publication, no sibling edits, no confidential data, no backend OXP access. Use verification-before-completion before any passing/completion claim.
- [ ] Update canonical validation documents only with completed measurements, listing blocked/failed suites explicitly. Update local Beads progress without destructive JSONL export: preserve records present only in JSONL.
- [ ] Return the result and remaining limitations to Rafael. Leave the merge/worktree uncommitted and remote unchanged; obtain new authorization before publication.

## Plan self-review

- Spec coverage: shared host/pins/identity (1–2), exact SDK binding (2), SRE (3), real NOA ingress (4), schedule-only internal NOA and trusted-process limits (5), names/platforms/schema/sequential operation (6), outages/concurrency/audit/execution/native interoperability (7), regression/evidence/no publication (8).
- Review Focus tests are owned by Tasks 1–2, 4–5 and 6–7, as listed above.
- Shared signatures are declared at their producing task and reused without renaming. CLI compatibility wrappers retain Financial modes; new scenario modes use their respective `run` modules.
- Execution requires a working Docker daemon, official OXP image already available locally, private Go-module access via existing authenticated `gh`, and configured local demo LLM credentials. Missing external dependencies are reported, not replaced with fake release evidence.
- This plan is ready for human review. No SRE/NOA hosted implementation is represented as completed by this document.
