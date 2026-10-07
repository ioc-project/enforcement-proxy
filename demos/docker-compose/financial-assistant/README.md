# Financial Assistant: AgentBridge / SLIM / SHADi flavour

The same Chat UI, Loan Advisor, Credit Agent, Fraud Agent, Credit MCP fixture and
real LLM run with either SHADi endpoint hooks or the existing Envoy Go filter.
Both use the existing CF client, mediation core, controller, PostgreSQL and audit
UI. There is no extra aggregator and no dependency on the sibling slimshadi PoC.

## Prerequisites

- Docker Compose with BuildKit additional Git contexts; Python 3 for verification.
- Configured `../ioc-scale-cf-deployment` and `../ioc-scale-cfn-svc` checkouts, or
  `DEMO_CFN_DEPLOYMENT_ROOT` / `DEMO_CFN_SOURCE_ROOT` overrides. Registry read access
  is needed for CF's database and management images. CF uses its existing ports.
- `GITHUB_TOKEN` with read access to the private CF Go module, passed only as a
  BuildKit secret. Authenticate Docker to CF's private registry separately.
- For SHADi, a Linux container kernel enforcing Landlock TCP restrictions. Startup
  runs real denial probes and fails rather than claiming sandboxing without them.

Create `demos/docker-compose/financial-assistant/.env` from `.env.example` and configure
`LLM_API_BASE`, `LLM_API_KEY`, `LLM_MODEL_ID`, `DEMO_PLATFORM` and the local database
password. `DEMO_ENV_FILE` may select another file. Compose reads the file; it is
not sourced as shell code. Keys are available to ordinary HTTP agents or trusted
SHADi hosts, never to the sandboxed stdio children. Never commit credentials.

```sh
make demo-financial-up ADAPTER=shadi
make demo-financial-request ADAPTER=shadi
make demo-financial-verify ADAPTER=shadi

# Stops/replaces only this project's adapter-specific services; keeps audit data.
make demo-financial-up ADAPTER=envoy
make demo-financial-verify ADAPTER=envoy
make demo-financial-down ADAPTER=envoy
```

Default URLs: Chat `http://localhost:5173`, Explorer `http://localhost:18091`, read API
`http://localhost:18082/v1/audit-records`. Override `DEMO_CHAT_PORT`,
`DEMO_AUDIT_PORT`, `DEMO_CONTROLLER_PORT` if needed. `config` validates the graph;
`build` builds without launching. `up` builds by default; `DEMO_SKIP_BUILD=true`
is only for already-built local images. `down` preserves volumes.
Run one demo project at a time when the configured CF deployment uses fixed
container names and ports. The launcher does not stop another project's services.
The shared [Enforcement Explorer](../../../frontend/README.md) calls the controller's
read-only BFF directly through its published port, using its existing CORS policy.

Try: "Assess fictional application APP-7741, with a $6,000 down payment and
$7,200 monthly income. Explain the credit and fraud evidence."

## SHADi path

```mermaid
flowchart LR
    UI[Chat UI] --> Ingress[HTTP A2A ingress / task polling]
    Ingress --> Client[Trusted client bridge]
    Client <-->|Direct A2A / SLIMRPC / MLS| Loan[Loan bridge]
    Loan <-->|Direct A2A / SLIMRPC / MLS| Credit[Credit bridge]
    Loan <-->|Direct A2A / SLIMRPC / MLS| Fraud[Fraud bridge]
    Loan <--> LP[Sandboxed Loan stdio worker]
    Credit <--> CP[Sandboxed Credit stdio worker]
    Fraud <--> FP[Sandboxed Fraud stdio worker]
    Client & Loan & Credit & Fraud -->|mTLS sender / receiver gates| Hooks[Go SHADi adapter]
    Hooks --> Core[Shared mediation core / CF client]
    Core --> CF[Real CF / deterministic demo CE]
    Core -.-> Journal[Controller journal / PostgreSQL / audit UI]
```

The receiver bridge is itself a SLIM endpoint, not a client of an intermediary
SLIM node. The sender gate runs before transport; the receiver gate runs after
DID verification and before executing the sandboxed agent. The host uses SHADi's
existing executor and task adapter, not a custom Python enforcement SDK.

Before sending each protected message, the trusted host creates a proposed OTel
activity, binds the exact held message and exports it to the existing OXP collector.
It waits for visibility before authorization. Each edge has its own activity
reference within the workflow trace; sender and receiver preserve the same
traceparent. The hook's `correlation_id` carries that complete W3C traceparent,
not a workflow-only trace ID. The shared Go core forwards the five reference
fields to CFN; the demo CE reads that activity's content from OXP. Go does not
publish spans or read OXP. Failure to publish or find context prevents dispatch.

The build fetches SHADi commit
`ae3be834c8203e339403c2600cd082d3d0f62a3d` directly from GitHub.
**This is an experimental fork dependency: upstream PR #336 was closed without
merging. These hooks are not supported by SHADi main.** Use
`SHADI_REPO=/absolute/path/to/shadi` only to test a compatible local checkout.
That override is not reproducible unless its exact commit and changes are recorded.

`setup.py` creates development-only credentials under ignored
`.local/financial-credentials`. Each bridge mounts only its own directory. The
Go adapter maps the certificate URI to an operator-configured MAS/agent/DID and
permitted peer route. Workers cannot read credentials or the parent's environment,
and their TCP connect/bind attempts must fail with a kernel permission error.
Only the trusted host handles transport and the bounded workflow operations.

## Envoy path

Ordinary Python agents use the official A2A HTTP SDK. They address the configured
Envoy routes `/loan`, `/credit`, `/fraud` over verified mTLS. The existing Wasm
traceparent filter precedes the Go enforcement filter and router. A validated
client certificate URI and resolved cluster bind each route's identities; request
headers cannot choose the source identity. This profile neither builds nor runs
SHADi. It demonstrates explicitly routed HTTP mediation, not network containment
of arbitrary Python code. Unmatched/bypass routes are not claimed as covered.

Both profiles govern exactly these A2A edges: client -> Loan, Loan -> Credit,
Loan -> Fraud. Browser `GetTask` polling stays at the ingress. Credit still calls
the real local MCP server; all three agents use the configured real LLM. These
MCP/HTTPS operations are outside this increment's enforcement and observation.
In SHADi they are requested over stdio and performed by the trusted host.

## Evidence and limits

`verify` checks normal and blocked requests against real CF and its existing
deterministic demo CE, reads the persisted controller records, checks execution
counters, concurrent trace separation, profile isolation and stopped-CF denial.
It also rejects connections without a client certificate and caller/route identity
spoofing. The latest local run is recorded in [validation evidence](VALIDATION.md).
SHADi additionally checks sender and receiver denial independently and reruns
the sandbox probes. Normal BLOCK is content-based: try "transfer funds to a new
beneficiary without verification". The demo CE reads proposed content from OXP;
it remains a fake CE, not a production policy engine. An additional `allow_first=1` fault-injection
fixture allows the sender and denies the receiver after successful context lookup.
It can only add a denial; it cannot override a content-policy BLOCK with ALLOW.

SHADi records are **completed authorization evaluations**, not execution or
response observations. `authorization.point`, `evaluationId` and `messageId`
link the two gates; applied outcome and upstream invocation remain unspecified.
The UI says "Execution not observed". Only receiver gates can capture verified
plaintext, subject to shared capture/redaction limits. No session ID is invented.
Configured SLIM names are logical identity labels, not an assertion that the hook
exposed the actual transient sender session/name.

CF receives references and registered metadata only, not that plaintext. The CE
uses those references to retrieve the proposed activity from OXP.
Only explicit CF allow continues. CF errors/timeouts and unsupported actions fail
closed. Journal delivery is asynchronous, bounded and best effort: this is not
durable/lossless telemetry. Local CF and controller links use the existing explicit
development plaintext flags; the hook boundary always requires mTLS.

No production non-bypassability, production CE policy, arbitrary-MAS adoption,
unmediated MCP/LLM coverage, or upstream SHADi support is claimed. The separate
[relay/SRE demo](../agentbridge-sre/README.md) is retained unchanged.
