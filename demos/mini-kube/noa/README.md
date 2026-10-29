# NOA on Minikube

Run the same published NOA MAS, demo-ce, CF and OXP platform as the
[Compose demo](../../docker-compose/noa/README.md), with either adapter.
Select this infrastructure with `infra=mini-kube`; configuration differences and
remaining validation gaps are listed below.

```sh
make demo name=noa adapter=envoy infra=mini-kube action=doctor
make demo name=noa adapter=envoy infra=mini-kube action=up
make demo name=noa adapter=envoy infra=mini-kube action=verify
```

Select `adapter=shadi` for the SHADi runtime and trusted hosts. The shared
`images=local|pull` selector also applies here: local builds are the default;
`images=pull` acquires published enforcement images, including the native MCP host.
`build=false` reuses demo helper images but still pulls enforcement in pull mode.
Startup preserves the current kubectl context and targets the selected demo
profile, defaulting to `ioc-istio-qualification`.

For a separate session, explicitly set `NOA_K8S_PROFILE=ioc-noa-<session>` and
its own `KUBECONFIG`. The optional `NOA_K8S_JOURNAL_TLS=true` Envoy profile uses
externally issued, per-writer journal Secrets. See
[credential references and rotation](docs/configuration.md#isolated-qualification-profile-and-journal-mtls).

Envoy mounts the shared `runtime/noa_demo/execution.py` wrapper in the moderator
and three specialist Pods. It installs execution receipts before calling the
upstream HTTP entrypoint; MCP uses `/app/bin/mcp-server`.

## Configuration

Read [configuration](docs/configuration.md) for environment precedence, image
selectors, Helm values, capacity and namespace details. CF `.env` is loaded first,
then the shared Compose NOA `.env`, optional Kubernetes overrides, and the shell.
The [shared defaults](../../docker-compose/noa/config/defaults.json) pin the MAS,
demo-ce and event exporter for both infrastructures. Secrets are Kubernetes
Secrets, separate from Helm values and rendered configuration.

Prerequisites: Docker, Python 3 with PyYAML, Go 1.25.9, Helm, kubectl, Minikube, crane,
private GHCR/module access and downloaded backend Go modules. Envoy adoption reads
the authoritative MAS CRD from the sibling `ioc-ce-casa` checkout without editing it.
Published amd64-only applications/workers need emulation on ARM. The isolated
profile starts with 6 CPUs/8 GiB; the complete OXP analysis stack can require more.
The measured full-stack run used 8 CPUs/10 GiB. Repeated startup reuses a healthy
profile; stopped or incomplete profiles are started before deployment.
Envoy's ABI preflight still builds a fixture from cached Go modules in pull mode;
it extracts the selected filter image instead of rebuilding the filter. SHADi pull
mode does not build Go artifacts.

Install the shared YAML dependency in the Python environment selected by `PYTHON`:

```sh
python3 -m pip install -r demos/docker-compose/noa/envoy-setup/requirements.txt
```

## Manual onboarding

Use the same sequence as Compose:

```sh
make demo name=noa adapter=envoy infra=mini-kube bootstrap=no action=up
bash scripts/demos/run-noa-mini-kube.sh port-forward
# In CFN UI: create the MAS and agents.
make demo name=noa adapter=envoy infra=mini-kube action=register-ce
# In CFN UI: associate the registered CE with the MAS.
make demo name=noa adapter=envoy infra=mini-kube action=attach mas_id=<uuid>
```

The platform-only mode starts CF/OXP/audit/UI, binds the workspace and leaves the
CE and NOA execution stopped. `register-ce` registers the real engine; `attach`
validates the selected MAS against Management Plane and starts the workload.
Use `adapter=shadi` consistently for that adapter. Automatic `bootstrap=yes`
creates/reuses the configured MAS and associates the CE.

## Commands and access

Both adapters support `config`, `images`, `doctor`, `build`, `up`, `verify`,
`status`, `logs`, `execution-containers`, `cf-stop`, `cf-start`, `reset`, `down`,
`test`, `register-ce` and `attach`. `config` renders public manifests without
applying them; it is not live qualification. `down` stops only the NOA execution
path, retaining platform/data. `reset` explicitly truncates audit records.

Run `bash scripts/demos/run-noa-mini-kube.sh port-forward` with `DEMO_ADAPTER=shadi`
when using SHADi. Loopback ports match Compose by default:

| Interface | Port | Override |
|---|---|---|
| NOA planner | 18090 | `NOA_UI_PORT` |
| Explorer | 18091 | `EXPLORER_UI_PORT` |
| Management API | 9000 | `MGMT_PORT` |
| Management UI | 9001 | `CF_UI_PORT` |
| Audit API | 18082 | `AUDIT_HTTP_PORT` |

If Compose is running simultaneously, choose free Kubernetes forwarded ports.

## Enforcement path

| Adapter | Governed traffic | Kubernetes implementation |
|---|---|---|
| Envoy | Six A2A send/stream routes, six MCP call/control routes, four LLM routes | Operator/Istio inbound A2A filters plus the Compose-derived mTLS MCP/LLM gateway |
| SHADi | Caller→planner ingress, moderator→three specialists and native MCP tools/call | Same Python runtime, A2A hosts, native MCP sender sidecars, private mTLS verifier and tool allow-lists as Compose |

SHADi routes each specialist's local MCP socket through a native sender host and
the shared MCP destination host; the applications receive no host credentials.
SHADi leaves LLM calls direct, as in Compose. Envoy uses application-owned Observe
context; gateway callers have their own certificates. The operator remains the A2A
enforcement owner. Health/discovery/control behavior follows the selected route
specification. No NetworkPolicy or production non-bypassability claim is implied.

One MAS ID from Management Plane is used by demo-ce, operator profiles or SHADi
identities. The proxy neither registers itself with CFN nor discovers a MAS from
pod location. See [validation](docs/validation.md) for actual evidence and limits.

Live Minikube checks passed for Envoy A2A/MCP/LLM and SHADi A2A, including CFN
outage. Separate rebuilt-host SHADi checks passed native MCP allow/block,
outage/recovery and destination execution assertions. The former direct HTTP MCP
bypass is now blocked by loopback colocation and a scoped eBPF init guard; the
governed native calls still passed after deployment. See [validation](docs/validation.md) for run IDs, the
separate MCP verification method and remaining coverage limits.
The 2026-10-26 standalone deployment tests used a CF contract fixture and do not
replace these real-platform demo runs. The current real-platform pass also checked
all four audit modes, restart behavior, retained data, existing-MAS manual attach,
Envoy → SHADi switching and first-flow recovery after a RabbitMQ restart.
The [remaining qualification limits](docs/validation.md#remaining-demo-qualification)
retain unqualified OXP semantics. The missing-header Istio correlation regression
now passes both real HCM/OTel and operator-injected xDS checks.

## Directory map

| Folder | Responsibility |
|---|---|
| [config/](config/.env.sample) | Optional Kubernetes environment overrides |
| [runtime/](runtime/run.py) | Lifecycle, environment, onboarding and adapter/platform values |
| [verification/](verification/verify.py) | Native Envoy/SHADi checks and evidence |
| [images/](images/Dockerfile.artifacts) | Package current Linux binaries |
| [helm/](helm/Chart.yaml) | Demo chart and local registry |
| [helm/files/](helm/files/mce_config.yaml) | Public CF platform scripts/configuration |
| [docs/](docs/configuration.md) | Configuration and validation reference |

The public launcher is [scripts/demos/run-noa-mini-kube.sh](../../../scripts/demos/run-noa-mini-kube.sh).
The reusable operator is an [optional component of the proxy chart](../../../deployments/helm/ioc-enforcement-proxy/operator.md).
The demo installs an operator-only release (`runtime.enabled=false`, `operator.enabled=true`),
preserving its existing release name and separate namespace without duplicating the demo stack.

### Protected local moderator identity

Set `NOA_K8S_PROTECTED_LOCAL=true` together with `NOA_K8S_JOURNAL_TLS=true`
for the Envoy profile. `cluster-up` provisions Calico and the pinned Istio CNI;
existing profiles must already have working Calico policy enforcement. The
moderator and specialists use dedicated ServiceAccounts, applications drop all
capabilities, and the application does not mount a Kubernetes API token. Helm
owns the ingress/egress policies, strict specialist mTLS, exact destination SANs
and the moderator-only specialist authorization policies. The UI-to-moderator
hop remains a local development HTTP hop with permissive inbound mesh TLS.
CF transport remains the explicit development plaintext setting. The protected
profile gives ClickHouse a four-CPU burst limit for synchronous native evidence
publication; SDK publication and CF decision deadlines remain unchanged.

The moderator's six outbound A2A rules bind the same two HTTP paths to three
exact native Envoy clusters. No request header supplies source identity or
selects a destination. Specialist inbound rules independently require the
moderator's mesh URI SAN. Both boundaries enforce and journal their decisions.
The existing specialist-to-gateway MCP/model mTLS configuration is retained.

After `up` or a configuration update, moderator Pods have **no local grants**.
Inspect the admitted Pods, active filters, CNI/network policy enforcement and
exact upstream TLS/SAN configuration before running
`action=approve-local`. This is the administrator's qualification attestation;
the action checks current CNI readiness, configured protections, binding hash and
Pod UID/IPs, while the operator checks admitted custody and active artifacts
before projecting grants. It does not grant future replicas. Confirm projection
and real allow/block/journal behavior before resuming traffic. Never treat
configuration presence or `ProxyReady` alone as proof of network enforcement.

Use `action=revoke-local` to stop the UI and moderator, wait for the old moderator
Pods to disappear, then remove grants. The protected `up`, `configure`, `adopt`
and `refresh` paths use this drain/revoke barrier before changing protected
configuration. Rotate a journal credential only after that barrier, update the
profile, inspect the new admitted Pods, approve their new UID/IP/hash and verify
acknowledged delivery. A Pod replacement requires fresh qualification and
approval even when its configuration hash is unchanged.
