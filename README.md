# ioc-scaling-enforcement-proxy

The **Enforcement node of the IoC Cognition Fabric** — the fabric's only in-path component. It
mediates all L9 conversations and tool calling in a multi-agent system (MAS), submits each message or
tool call to the **Enforcing Cognition Fabric APIs**, and applies the returned **`Disposition`**.
*allow* and *block* are the initial delivery; *modify* and *inject* remain the target architecture but
are **deferred, not dropped**
([ADR 0013](docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)).

The Enforcing tier of the fabric *"need[s] the enforcement proxy to be in-the-middle."* Without it,
governance engines like CASA and Detective Investigations can observe a MAS but never change what it
does. Read [`docs/charter.md`](docs/charter.md) for the full argument.

## Current status

**Enforcement foundation in progress.** The repository now contains the proxy-owned AuditRecord API,
PostgreSQL audit store, CF enforcement client, read-only BFF, and an explicitly configured HTTP
development harness. It does **not** yet claim L9/tool-call classification, tracing emit, or the
other deployment flavors; those require their respective contracts and adapters.

The dated commitment is a **working prototype and demo of end-to-end enforcement on a Kubernetes MAS
on 2026-12-15** — see [`docs/roadmap.md`](docs/roadmap.md).

## Run it

The current runnable surface is the **enforcement foundation**: PostgreSQL, the
operator/audit BFF, and an explicitly configured HTTP standalone harness. CFN and
the mediated MAS/upstream are external dependencies; this repository does not start
or simulate them.

### Development: local Go process

Prerequisites: Go `1.25.9`, PostgreSQL, and a reachable CFN enforcement endpoint.
Create your local configuration from the tracked example; never commit the copied
file.

```bash
cp backend/.env.sample backend/.env
set -a
source backend/.env
set +a
cd backend
go run ./cmd/ioc-proxy-standalone
```

For this mode, set a unique `DB_PASSWORD` in the copied `backend/.env`, set
`CF_ENFORCEMENT_ADDRESS` to the CFN gRPC address, and set `UPSTREAM_URL` to the MAS
service. The sample intentionally permits plaintext CF traffic for local development
only.

### Development: Docker Compose

The operator plus PostgreSQL:

Set `IOC_DEV_POSTGRES_PASSWORD` in your shell or in an ignored `.env` file at the repository root; Docker Compose loads that file automatically.

```bash
read -rs IOC_DEV_POSTGRES_PASSWORD
export IOC_DEV_POSTGRES_PASSWORD
make run-dev
```

The same stack plus the standalone HTTP harness on `:8080`:

```bash
read -rs IOC_DEV_POSTGRES_PASSWORD
export IOC_DEV_POSTGRES_PASSWORD
CF_ENFORCEMENT_ADDRESS=host.docker.internal:9003 \
UPSTREAM_URL=http://host.docker.internal:8088 \
make run-dev-proxy
```

The Compose development defaults use plaintext CF traffic. Stop the local stack with:

```bash
make run-dev-down
```

If you created the local PostgreSQL volume before changing its password, reset that development-only volume before restarting. This deletes its local audit records:

```bash
docker compose -f deployments/compose/enforcement-foundation.yaml down -v
```

### Build and production configuration

Production deployment manifests are not shipped yet. Build the current images with
BuildKit SSH forwarding, which is required only to download the private CFN Go
module:

```bash
docker build --ssh default \
  --target standalone \
  -f deployments/docker/Dockerfile.enforcement-proxy-builder \
  -t ioc-enforcement-proxy-standalone:dev .

docker build --ssh default \
  --target operator \
  -f deployments/docker/Dockerfile.enforcement-proxy-builder \
  -t ioc-enforcement-proxy-operator:dev .
```

Before deploying either image, provide `IOC_REQUEST_STORE_DSN`,
`CF_ENFORCEMENT_ADDRESS`, `MAS_ID`, `SOURCE_AGENT_ID`,
`DESTINATION_AGENT_ID`, `MEDIATED_HTTP_PATHS`, and `UPSTREAM_URL` through your
deployment configuration. Set `CF_ENFORCEMENT_ALLOW_PLAINTEXT=false`; the current
client then uses TLS with the workload's system trust store. Custom CA and mTLS
configuration are not exposed through environment variables yet, so do not claim
those production modes are configured until they are implemented.

Run the available checks before building or opening a PR:

```bash
make test
make build
```

## Architecture direction

- **Mediate, then apply.** The proxy sits in the path of L9 conversations and tool calling. For each
  item it submits to the Enforcing CF APIs and applies the `Disposition`. The target architecture is
  wider than a gate — **modify** (amend the item) and **inject** (add messages into an L9 interaction)
  are first-class in it — but the initial delivery is `allow` and `block`, and a build that receives a
  disposition it does not implement must fail explicitly rather than downgrade
  ([ADR 0013](docs/decisions/0013-allow-block-first-modify-and-inject-deferred.md)). The proxy is
  mechanism; a Cognition Engine decides — and **CF, not the proxy, calls the CEs**
  ([ADR 0015](docs/decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)).
- **Two contracts, both with CF — and no third.** **Enforcement** (`ioc.cf.enforcement.v1`) submits a mediated
  item and waits for a `Disposition`. **Tracing** (`ioc.cf.tracing.v1`) emits the correlated trace
  into **CF ingestion** and gets back only an `IngestAck`. Both are outbound; the proxy has no
  inbound contract and no fabric read path. It does not talk to OXP — see
  [ADR 0009](docs/decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).
- **Kubernetes first, six flavors.** Sidecar + Envoy filter is the default, since most production MAS
  deployments run on Kubernetes. Also **eBPF**, a dedicated **Cilium** flavor, a **container
  supervisor** that runs as PID 1 inside the agent's container for MAS deployed without Kubernetes,
  and an in-process **interceptor SDK** for development and testing — the adoption accelerator,
  because it reduces a first encounter with enforcement to an import. The sixth is the **SLIM
  mediation endpoint**, the only one not on HTTP: SLIM encrypts payloads end-to-end with MLS, so
  mediating it means *being* a SLIM endpoint rather than intercepting one
  ([ADR 0010](docs/decisions/0010-slim-mediation-endpoint-flavor.md)). All six implement the same
  `Disposition` contract. Traffic reaches the proxy **transparently or by delegation**; transparent is
  what black-box MAS requires.
- **One tier of three needs us.** *Analytics* is read-only and *Active* can talk to the MAS but not
  change it; **Enforcing** can block, modify, and inject, and is the only tier requiring an in-path
  component. That is the whole reason this project exists — the other two are not ours to build.
- **White-box and black-box.** White-box MAS are instrumented with an **OpenTelemetry-based SDK**.
  Black-box MAS are neither owned nor instrumented, so **the proxy propagates and emits traces
  itself** through eBPF or Envoy filters — enforcement from a deployment change alone. Black-box is
  the adoption story, not a fallback. Both models emit to CF ingestion.
- **Enforce; don't reach back into the fabric.** CF owns ingestion, trajectories, and decisions. The
  **Cognition Engines** consume the trajectories CF reconstructs and `Publish` / `Retrieve-Notify` on
  the **Cognition Store**; CF attaches trajectory context to the submitted item before a CE sees it.
  The proxy submits what it mediated and emits what it applied — which keeps it thin and keeps
  fabric-lookup latency off a live agent conversation.
- **Evidence.** One auditable record per mediated item, carrying the submitted form, the disposition,
  and the applied form — so any amendment is reconstructable, and a block proves the upstream was
  never called.

## Repository layout

- `backend/`, `frontend/`, `wasm/`, `sdk/` (the interceptor SDK data path), `deployments/` (including
  the Cilium flavor and the container-supervisor images), `scripts/` — the main software components.
  The enforcement foundation is implemented under `backend/`, `deployments/`, and `scripts/`;
  the remaining component READMEs describe target work. Start with
  [`backend/README.md`](backend/README.md).
- [`docs/`](docs/README.md) — charter, architecture, roadmap, specs, decisions, and the rest of the
  required template set.
- The roadmap lives in Beads; the narrative is [`docs/roadmap.md`](docs/roadmap.md).

## Project guides

- [`docs/charter.md`](docs/charter.md) — the problem, why now, scope, goals, and KPIs. **Start here.**
- [`docs/architecture.md`](docs/architecture.md) — the architecture of record.
- [`docs/glossary.md`](docs/glossary.md) — start here if a term is unfamiliar.
- [`.tome/wiki.md`](.tome/wiki.md) — ingest steering for the TOME agent.
- [`AGENTS.md`](AGENTS.md) and [`CLAUDE.md`](CLAUDE.md) — contributor and agent workflow.
- Task tracking uses Beads. In an initialized workspace, run `bd prime`, then `bd ready` to find work.
