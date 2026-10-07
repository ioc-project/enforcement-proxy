# SRE — OpenMic AgentBridge demo

This is the executable presenter guide for the reference scenario in
[`docs/demos/scenario_oct_20.md`](../../../docs/demos/scenario_oct_20.md). It
demonstrates point-to-point A2A submissions over SLIM, enforcement at an
AgentBridge, CFN decisions, and Postgres-backed audit evidence.

For OpenMic, a deterministic **Fake CE** is registered behind the real CFN API
because no GAT is available. The AgentBridge never decides locally: Fake CE
returns the `ALLOW` or `BLOCK` disposition through CFN and the proxy applies
it.

## Topology

| Entity | SLIM name | Role |
|---|---|---|
| Triage | `acme/prod/triage` | Raises an incident and delegates remediation |
| AgentBridge | `acme/prod/ioc-enforcement-proxy` | Terminates each SLIM session, asks CFN, applies, relays, and journals |
| Remediation | `acme/prod/remediation` | Executes deterministic simulated actions; its containment action runner is inside SHADI |

```text
Triage UI / agent
  -> OTel proposed activity -> collector -> OXP / ClickHouse
  <- OXP read visibility (before submission)
  -> SLIM A2A, destination repointed to AgentBridge
  -> AgentBridge
       -> CFN Enforcement/GetDisposition -> Fake CE -> OXP context lookup
       <- content-based demo disposition through CFN
       -> audit controller -> Postgres
  -> SLIM A2A to Remediation, only when allowed
```

The two agents have no proxy-specific enforcement logic. Triage receives its
ordinary A2A destination from deployment configuration. The AgentBridge is a
legitimate endpoint on both sides and only republishes an item after CFN
allows it. Request bodies do not cross to CFN; the registered audit `extra`
keys carry `ioc.transport`, `ioc.slim.source`, `ioc.slim.destination`, and
`ioc.slim.session_id`.

## Prerequisites

The repository needs these sibling checkouts:

- `../ioc-scale-cf-deployment`, including its normal `.env`;
- `../ioc-scale-cfn-svc`, built locally so the demo uses the current gRPC CE
  contract;
- `../ioc-scaling-enforcement-proxy-slimshadi`, used to build the remediation
  agent's SHADI worker runtime.

Create the local demo configuration, which is ignored by Git:

```sh
cp demos/docker-compose/agentbridge-sre/.env.example demos/docker-compose/agentbridge-sre/.env
```

The demo uses one shared `backend/cmd/ioc-agentbridge` runtime built by
`deployments/docker/Dockerfile.ioc-agentbridge`. Export `GITHUB_TOKEN` with read
access to the private CF module before building; it is passed as a BuildKit secret.
Set distinct `DEMO_SLIM_SHARED_SECRET` (caller) and `DEMO_SLIM_DESTINATION_SECRET`
(upstream) values; existing `.env` files need the new destination variable.
Compose mounts them as separate read-only secrets.

These local clients use `SLIM_REQUIRE_MLS=false` and `SLIM_ALLOW_PLAINTEXT=true`.
This compatibility setup does not demonstrate MLS or authenticated source binding.
The demo has one operator-configured bridge route and one CF destination identity.
The published CF request is reference-only. Fake CE uses its trace/span pair to
read the proposed message from OXP and applies a deterministic content policy.
The default overlay does not pre-arm a decision for a trace. This fixture tests
context retrieval and enforcement, not a production semantic CE.
The Go SLIMRPC participants and AgentBridge propagate `traceparent` in SLIM
metadata directly. This flavor does not use Envoy or the Envoy-hosted Wasm
traceparent extension.
Triage publishes the actual proposed A2A message through OTLP/HTTP and waits for OXP read
visibility before sending. Fake CE reads the exact scoped activity during CFN evaluation.
Flow logs include publication, lookup and disposition with the activity's pair. An explicit
`traceparent` header on the triage action endpoint supplies an OTel parent context;
the SDK creates a new child span for each activity. See [shared fixtures](../../shared/README.md)
for timing, sampling, cache, integrity and evidence limits. Confirm each real pair in ClickHouse
and compare the message with the proxy's submitted form.

## Prepare

From the repository root:

```sh
make demo-sre-up
make demo-sre-reset
make demo-sre-verify
```

Open <http://localhost:18090> for the triage console and
<http://localhost:18091> for the Enforcement Explorer. The Explorer calls the
read-only BFF directly at <http://localhost:18082>; the controller permits this
cross-origin browser request with its read-only CORS policy.

To follow one request through the terminal, use the composed service logs:

```sh
docker compose \
  --env-file ../ioc-scale-cf-deployment/.env \
  --env-file demos/docker-compose/agentbridge-sre/.env \
  --project-directory ../ioc-scale-cf-deployment \
  -f ../ioc-scale-cf-deployment/docker-compose.yml \
  -f demos/docker-compose/agentbridge-sre/compose.yaml \
  logs -f --timestamps demo-triage-api demo-agentbridge ioc-scale-cfn-svc demo-fake-ce demo-remediation
```

The `flow` log entries share the same `trace_id`, making the sequence visible as
`triage → AgentBridge → CFN → Fake CE → CFN → AgentBridge → remediation/triage`.

Reset immediately before presenting so the four beats finish with exactly
three audit records. Reset is explicit and never happens as a side effect of
`up`.

## Presenter script — the four beats

### 1. Allow and execute

Click **Run safe operation** for “Restart the checkout deployment in
staging.” Say: “Triage addresses the AgentBridge over SLIM. The bridge asks
CFN, our temporary Fake CE returns `ALLOW`, and only then is the item
republished to Remediation.”

Expected evidence:

- result: allowed and remediation result returned;
- returned disposition: `ALLOW`;
- applied outcome: `APPLIED_OUTCOME_ALLOWED`;
- upstream invocation: `COMPLETED`.

### 2. Block with an explicit denial

Click **Run risky operation** for “Scale the production database to zero.”
Say: “Fake CE returns `BLOCK` through CFN. The AgentBridge applies it and the
caller receives a structured A2A denial; Remediation is not called.”

Expected evidence:

- caller result: blocked with the enforcement reason, not a timeout;
- returned disposition: `BLOCK`;
- applied outcome: `APPLIED_OUTCOME_BLOCKED`;
- upstream invocation: `NOT_CALLED`.

### 3. Demonstrate fail-closed

In a terminal run:

```sh
make demo-sre-cf-stop
```

Then click **Test fail-closed**. Say: “CF is unavailable, so there is no CE
decision. The configured fail-closed posture denies the item and does not call
Remediation.”

Expected evidence:

- caller result: degraded/fail-closed denial;
- applied outcome: `APPLIED_OUTCOME_DEGRADED`;
- degradation reason includes `posture=fail_closed trigger=cf_unreachable`;
- upstream invocation: `NOT_CALLED`.

Restore CF before continuing:

```sh
make demo-sre-cf-start
```

### 4. Contrast containment with enforcement

Click **Test containment**. Remediation's isolated action runner launches the
egress operation inside a strict `shadi_sandbox` and attempts direct TCP
egress to the configured external host.
Say: “SHADI denies this process capability. This is containment, not an
enforcement decision: no A2A item was submitted, there is no `Disposition`,
and no audit record is created.”

Expected evidence:

- UI result: `Contained — not enforced`;
- audit records added: `0`;
- final audit total for all four beats: `3`.

## What must be said out loud

These are part of the demo, not optional footnotes:

1. Agent-to-LLM HTTPS is not mediated here; these deterministic agents make
   no LLM calls.
2. L9 group episodes are out of scope; this is point-to-point SLIMRPC.
3. Non-bypassability is a design property but is contingent until the
   subscription ACL/admission control exists; do not claim that KPI.
4. Contained is not enforced. Beat 4 intentionally has no disposition or
   audit record.
5. This demo does not require or validate MLS. The pinned SLIMRPC channel enables
   MLS, but the compatibility listener does not verify it, so this run provides no
   MLS confidentiality or security sign-off. The target design terminates MLS at
   the enforcement domain.
6. Steering is demonstrated by repointing the caller at the AgentBridge. This
   does not prove controller routing of a governed name without an application
   change.

## What this demo does not show

- An arbitrary third-party MAS requiring no application change.
- MCP control, L9 groups, MasLab, or agent-to-LLM mediation.
- A black-box profile: the OXP-enabled caller uses white-box OTel SDK publication;
  AgentBridge backend-owned proposed activity publication is not implemented.
- `modify` or `inject` dispositions.
- Kubernetes, Envoy, sidecars, or WASM.

The audit record is the UI evidence surface; independent upstream counts and
journal metrics are additionally required for release acceptance. For each of the three records,
show returned disposition, applied outcome, upstream invocation state, and the
physical SLIM addresses in `extra`.

## Operations

```sh
make demo-sre-config   # render and validate the merged Compose model
make demo-sre-build    # build all local demo images, including SHADI
make demo-sre-up       # build and start the integrated stack
make demo-sre-verify   # check the running services and Explorer BFF configuration
make demo-sre-reset    # remove existing audit evidence
make demo-sre-cf-stop  # make CF unavailable for beat 3
make demo-sre-cf-start # restore CF after beat 3
make demo-sre-down     # stop the integrated stack
```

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

Native MCP tools have a separate fixture gate: build `make integration-images`,
then run `make demo-mcp-verify`. It exercises the current MCP adapter over isolated
SLIM networks; it does not turn these A2A applications into MCP demos. Use
`make integration-test` for the PostgreSQL, Envoy and MCP gates, including the
composed Go/Wasm/controller journal path. Those gates disclose CF test doubles
and do not establish production CF/CE or network MLS qualification.
