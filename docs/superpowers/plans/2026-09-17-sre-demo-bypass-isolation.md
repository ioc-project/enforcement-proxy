# SRE Demo Bypass Isolation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the SRE demo prove that Triage cannot invoke Remediation except through AgentBridge, while preserving its A2A/SLIM allow, block, fail-closed and audit evidence.

**Architecture:** Compose supplies independent ingress and egress SLIM nodes on separate Docker networks. Triage joins ingress, Remediation joins egress, and AgentBridge alone joins both. The relay has explicit ingress and egress endpoint configuration, retains separate credentials, and a dedicated probe proves that a direct route from ingress to Remediation cannot connect or invoke it.

**Tech Stack:** Go 1.25, AGNTCY SLIM bindings 1.4, A2A/SLIMRPC, Docker Compose, Python unittest.

**Spec:** `docs/superpowers/specs/2026-09-17-sre-demo-bypass-isolation-design.md`

## Global Constraints

- Scope is the point-to-point A2A/SLIMRPC SRE integration profile only; do not add MCP, group channels, content-based CE decisions, or a production non-bypassability claim.
- CF remains reference-only; preserve `ioc.transport`, `ioc.slim.source`, `ioc.slim.destination`, and `ioc.slim.session_id` in audit `extra`.
- Allow forwards unchanged; block and CF failure return explicit A2A failed-task responses; deny paths must not invoke Remediation.
- The isolation proof is local Compose deployment evidence, not proof of a shipped SLIM subscription ACL, controller steering, MLS identity binding, or arbitrary-MAS support.
- Preserve `SLIM_REQUIRE_MLS=false` for the existing local demo clients; do not weaken the production default of `true`.
- The ingress and egress secret files remain distinct and must be available only to AgentBridge; no secret value is committed.

---

## File Structure

| File | Responsibility |
|---|---|
| `backend/internal/agentbridge/config.go` | Parse and validate independent ingress/egress SLIM endpoints. |
| `backend/internal/agentbridge/config_test.go` | Establish invalid/missing endpoint behavior and secure defaults. |
| `backend/pkg/agentbridge/runtime.go` | Connect ingress listener and outbound transport to separate SLIM endpoints. |
| `backend/pkg/agentbridge/runtime_test.go` | Keep secret validation and add endpoint-specific runtime coverage where possible. |
| `demos/agentbridge-sre/agent/main.go` | Provide a bypass-probe role which exits successfully only when direct destination access fails. |
| `demos/agentbridge-sre/agent/main_test.go` | Test bypass-probe outcome mapping without a live Docker network. |
| `demos/agentbridge-sre/compose.yaml` | Define the two SLIM nodes, isolated networks, endpoint environment, secrets and bypass-probe service. |
| `scripts/demo.sh` | Run the bypass probe during `demo-sre-verify`; preserve existing lifecycle commands. |
| `scripts/test_dev_commands.py` | Validate the verifier invokes the bypass probe and Compose contains the isolation topology. |
| `demos/agentbridge-sre/.env.example` | Name the two local secrets without supplying production credentials. |
| `demos/agentbridge-sre/README.md` | Explain the local topology and accurately limit the non-bypassability claim. |

### Task 1: Split AgentBridge endpoint configuration

**Files:**
- Modify: `backend/internal/agentbridge/config.go`
- Modify: `backend/internal/agentbridge/config_test.go`

**Interfaces:**
- Produces: `Config.IngressEndpoint string` and `Config.EgressEndpoint string`.
- Produces: `ConfigFromEnv(getenv func(string) string) (Config, error)` accepting `SLIM_INGRESS_URL` and `SLIM_EGRESS_URL`.
- Consumes: current `Route`, `SLIM_SOURCE_SECRET_FILE`, `SLIM_DESTINATION_SECRET_FILE`, `SLIM_ALLOW_PLAINTEXT` and `SLIM_REQUIRE_MLS` semantics.

- [ ] **Step 1: Write the failing endpoint-validation tests**

In `validEnv`, replace `SLIM_URL` with `SLIM_INGRESS_URL` and `SLIM_EGRESS_URL`, both initially `https://slim.example:46357`. Add cases that set each endpoint to empty, `https://user:password@slim`, `https://slim/path`, or `http://slim:46357` without `SLIM_ALLOW_PLAINTEXT=true`. Assert `ConfigFromEnv` rejects every case.

```go
func TestConfigRequiresIndependentSLIMEndpoints(t *testing.T) {
    env := validEnv()
    env["SLIM_EGRESS_URL"] = ""
    if _, err := ConfigFromEnv(func(k string) string { return env[k] }); err == nil {
        t.Fatal("missing egress endpoint accepted")
    }
}
```

- [ ] **Step 2: Run the focused test and verify it fails**

Run: `cd backend && go test ./internal/agentbridge -run 'TestConfigRequiresIndependentSLIMEndpoints|TestConfigRejectsUnsafeOrIncompleteRoutes' -count=1`

Expected: FAIL because the current config has only `SLIM_URL`.

- [ ] **Step 3: Implement explicit ingress and egress parsing**

Replace `Config.Endpoint` with `IngressEndpoint` and `EgressEndpoint`. Extract the current strict URL validation into a helper with signature:

```go
func parseSLIMEndpoint(key, raw string, allowPlaintext bool) (string, error)
```

Call it for `SLIM_INGRESS_URL` and `SLIM_EGRESS_URL`; errors must name the invalid environment key. Keep `SLIM_ALLOW_PLAINTEXT` as the sole opt-in for `http` on both endpoints. Reject the old `SLIM_URL` key with a migration error so deployment configuration cannot silently use a single node.

- [ ] **Step 4: Update the sample-environment regression**

In `TestEnvSampleContainsRequiredRuntimeSettings`, override both endpoint keys and remove its `SLIM_URL` override. Update `backend/.env.sample` in the same task to contain secure `SLIM_INGRESS_URL` and `SLIM_EGRESS_URL` examples.

- [ ] **Step 5: Run tests**

Run: `cd backend && go test ./internal/agentbridge -count=1`

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend/internal/agentbridge/config.go backend/internal/agentbridge/config_test.go backend/.env.sample
git commit -m "feat(agentbridge): configure separate SLIM endpoints"
```

### Task 2: Connect the native relay across the two SLIM domains

**Files:**
- Modify: `backend/pkg/agentbridge/runtime.go`
- Modify: `backend/pkg/agentbridge/runtime_test.go`

**Interfaces:**
- Consumes: `Config.IngressEndpoint`, `Config.EgressEndpoint`, `Config.AllowPlaintext`.
- Produces: a relay that subscribes its bridge application on ingress and its `-egress` application on egress.

- [ ] **Step 1: Write a failing endpoint-connection unit test**

Extract connection creation into a package-private helper and test it with an invalid endpoint, so the test does not need a live node:

```go
func TestConnectionConfigUsesPlaintextOnlyWhenExplicit(t *testing.T) {
    if got := connectionConfig("http://slim:46357", true); got == nil {
        t.Fatal("missing insecure connection config")
    }
}
```

Use the concrete `*slim.ClientConfig` return type provided by the bindings if available; otherwise test the helper through a fake `connect` function injected into `serve`.

- [ ] **Step 2: Run the focused test and verify it fails**

Run: `cd backend && go test -tags slim ./pkg/agentbridge -run TestConnectionConfigUsesPlaintextOnlyWhenExplicit -count=1`

Expected: FAIL because the helper does not exist.

- [ ] **Step 3: Route the two applications to their own endpoints**

In `serve`, create two connections:

```go
ingressConnection, err := service.Connect(connectionConfig(config.IngressEndpoint))
egressConnection, err := service.Connect(connectionConfig(config.EgressEndpoint))
```

Subscribe `app` / `config.Route.Bridge` only through `ingressConnection`. Subscribe `egress` / `bridge-egress` and create `slim.ChannelNewWithConnection(egress, destination, &egressConnection)` only through `egressConnection`. Ensure both `Disconnect` calls are deferred and errors identify ingress or egress.

- [ ] **Step 4: Run native unit tests**

Run: `cd backend && go test -tags slim -race -timeout 60s ./pkg/agentbridge ./internal/agentbridge`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend/pkg/agentbridge/runtime.go backend/pkg/agentbridge/runtime_test.go
git commit -m "feat(agentbridge): relay across ingress and egress SLIM nodes"
```

### Task 3: Add an executable direct-bypass probe

**Files:**
- Modify: `demos/agentbridge-sre/agent/main.go`
- Modify: `demos/agentbridge-sre/agent/main_test.go`

**Interfaces:**
- Produces: command role `bypass-probe`.
- Consumes: `SLIM_BYPASS_URL`, `SLIM_BYPASS_DESTINATION`, and the ingress-only caller secret.
- Produces: process exit `0` only when direct connection or invocation fails; exit nonzero if direct invocation completes.

- [ ] **Step 1: Write failing probe-result tests**

Add a pure helper that maps the direct attempt outcome to an error:

```go
func bypassResult(err error) error {
    if err == nil { return errors.New("bypass unexpectedly reached remediation") }
    return nil
}
```

Test both paths: a synthetic `errors.New("no such host")` returns nil; nil returns an error containing `unexpectedly reached`.

- [ ] **Step 2: Run the focused test and verify it fails**

Run: `cd demos/agentbridge-sre/agent && go test -run TestBypassResult -count=1`

Expected: FAIL because `bypassResult` does not exist.

- [ ] **Step 3: Implement the bypass-probe role**

Extend the role switch so `bypass-probe` creates a SLIM app with `SLIM_NAME=acme/prod/triage-bypass-probe`, connects only to `SLIM_BYPASS_URL`, creates an A2A transport for `SLIM_BYPASS_DESTINATION`, and sends a small `a2a.NewMessage` with `ReturnImmediately: false`. Apply a context timeout of five seconds. Pass any connect, channel, or SendMessage failure to `bypassResult`; return its result. Do not call CF or the audit controller from this role.

- [ ] **Step 4: Run agent tests**

Run: `cd demos/agentbridge-sre/agent && go test ./...`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add demos/agentbridge-sre/agent/main.go demos/agentbridge-sre/agent/main_test.go
git commit -m "test(demo): add direct SLIM bypass probe"
```

### Task 4: Isolate the SRE Compose topology and wire verification

**Files:**
- Modify: `demos/agentbridge-sre/compose.yaml`
- Modify: `demos/agentbridge-sre/.env.example`
- Modify: `scripts/demo.sh`
- Modify: `scripts/test_dev_commands.py`

**Interfaces:**
- Consumes: `SLIM_INGRESS_URL`, `SLIM_EGRESS_URL`, `SLIM_BYPASS_URL` and the probe role from Task 3.
- Produces: Compose networks `slim-ingress` and `slim-egress`; service `demo-bypass-probe`; `demo-sre-verify` fails if it can reach Remediation.

- [ ] **Step 1: Write failing command and topology tests**

Add Python assertions that `compose.yaml` contains both named networks; `demo-triage-api` belongs only to `slim-ingress`; `demo-remediation` belongs only to `slim-egress`; `demo-agentbridge` belongs to both; and `scripts/demo.sh` invokes `compose run --rm demo-bypass-probe` in the SRE `verify` branch.

```python
self.assertIn("slim-ingress:", compose)
self.assertIn("slim-egress:", compose)
self.assertIn("compose run --rm demo-bypass-probe", script)
```

- [ ] **Step 2: Run the focused test and verify it fails**

Run: `python3 scripts/test_dev_commands.py -k bypass`

Expected: FAIL because the topology and verifier are not present.

- [ ] **Step 3: Define two nodes and network memberships**

Replace `demo-slim-node` with `demo-slim-ingress` and `demo-slim-egress`, each using the existing server configuration and its own Compose network. Attach Triage and the bypass probe only to ingress; attach Remediation only to egress; attach each AgentBridge service to both. Keep controller, CF, Postgres, UI and containment on the default network as required for their existing endpoints; do not attach Triage to `slim-egress`.

- [ ] **Step 4: Configure endpoints and secrets**

Set these exact values:

```yaml
SLIM_INGRESS_URL: http://demo-slim-ingress:46357
SLIM_EGRESS_URL: http://demo-slim-egress:46357
SLIM_BYPASS_URL: http://demo-slim-egress:46357
SLIM_BYPASS_DESTINATION: acme/prod/remediation
```

Triage gets `SLIM_URL=http://demo-slim-ingress:46357` and only `DEMO_SLIM_SHARED_SECRET`. Remediation gets `SLIM_URL=http://demo-slim-egress:46357` and only `DEMO_SLIM_DESTINATION_SECRET`. AgentBridge continues mounting both secret files. Define `demo-bypass-probe` using the SRE-agent image, command `--role bypass-probe`, no default network, and only `slim-ingress`.

- [ ] **Step 5: Run the probe through the normal verifier**

In the SRE branch of `scripts/demo.sh`, retain `compose ps --status running` and then execute:

```bash
compose run --rm demo-bypass-probe
```

The command exits nonzero if the direct route succeeds, causing `make demo-sre-verify` to fail.

- [ ] **Step 6: Render Compose and run command tests**

Run: `DEMO_ENV_FILE=demos/agentbridge-sre/.env.example bash scripts/demo.sh sre config >/tmp/sre-isolated-compose.yaml && python3 scripts/test_dev_commands.py`

Expected: PASS. Inspect the rendered file: `demo-triage-api` must not list `slim-egress` and `demo-remediation` must not list `slim-ingress`.

- [ ] **Step 7: Commit**

```bash
git add demos/agentbridge-sre/compose.yaml demos/agentbridge-sre/.env.example scripts/demo.sh scripts/test_dev_commands.py
git commit -m "feat(demo): isolate the SRE SLIM route"
```

### Task 5: Align demo narrative and execute composed evidence

**Files:**
- Modify: `demos/agentbridge-sre/README.md`
- Modify: `docs/demos/scenario_oct_20.md`

**Interfaces:**
- Consumes: the local-only evidence established by Tasks 1–4.
- Produces: accurate instructions and claims for the integration profile.

- [ ] **Step 1: Add the local isolation claim with its limit**

In the SRE README, explain that the stack uses ingress and egress SLIM nodes and that only AgentBridge joins both. State that `make demo-sre-verify` runs a direct-bypass probe. Add this exact qualification: "This demonstrates isolation in the local Compose deployment; it does not prove SLIM subscription ACLs, controller steering or production non-bypassability."

- [ ] **Step 2: Correct the scenario evidence language**

In `docs/demos/scenario_oct_20.md`, change the current unconditional statement "Non-bypassability is unproven" to distinguish the local Compose route-isolation proof from the still-open global claim. Retain the warning that subscription ACLs are unproven and do not count local evidence as a KPI for arbitrary deployments.

- [ ] **Step 3: Run documentation validation**

Run: `make docs-beads-check && git diff --check`

Expected: PASS.

- [ ] **Step 4: Build and execute the required SRE proof**

Run:

```bash
make demo-sre-up
make demo-sre-reset
make demo-sre-verify
curl -fsS -X POST http://127.0.0.1:18090/api/actions/allow
curl -fsS -o /tmp/sre-block.json -w '%{http_code}\n' -X POST http://127.0.0.1:18090/api/actions/block
make demo-sre-cf-stop
curl -fsS -o /tmp/sre-degraded.json -w '%{http_code}\n' -X POST http://127.0.0.1:18090/api/actions/degraded
make demo-sre-cf-start
```

Expected: allow returns `ALLOWED`; block and degraded return HTTP `403` with `BLOCKED` and `DEGRADED`; `demo-sre-verify` reports a successful failed-bypass probe. Query `/audit/v1/audit-records` and assert allow is `COMPLETED`, block and degraded are `NOT_CALLED`, and the bypass probe adds no audit record.

- [ ] **Step 5: Run full checks**

Run: `make test build agentbridge-test && make docs-beads-check`

Expected: PASS. State that this is local integration evidence with CF and deterministic Fake CE, not live MLS or production ACL validation.

- [ ] **Step 6: Commit**

```bash
git add demos/agentbridge-sre/README.md docs/demos/scenario_oct_20.md
git commit -m "docs(demo): document local SLIM bypass isolation"
```

## Self-review

- Spec coverage: Tasks 1–2 implement the two endpoints and bridge-only dual connectivity. Tasks 3–4 add and execute the direct bypass proof. Task 5 preserves the existing four demo beats and limits the claim to local Compose evidence.
- No placeholders: every task names files, command lines, interfaces and expected outcomes.
- Type consistency: `IngressEndpoint`, `EgressEndpoint`, `SLIM_INGRESS_URL`, `SLIM_EGRESS_URL`, `SLIM_BYPASS_URL`, `SLIM_BYPASS_DESTINATION`, and `bypass-probe` are used consistently across configuration, runtime, Compose and tests.
