# SRE — SHADi and Envoy demo

The Triage UI delegates simulated remediation through the shared SHADi host.
The Go `ioc-shadi-hooks` service asks real CFN for authorization at both sender
and receiver. The deterministic Fake CE resolves the activity from real OXP;
it is not CASA or production semantic authorization.

## Flow

`UI → Triage ingress → Python OTel proposed activity → collector/OXP → sender hook → SLIMRPC → receiver hook → sandboxed remediation → response`

Both hooks call `ioc-shadi-hooks → CFN → Fake CE → OXP`. A sender block prevents
sending; a receiver block prevents execution. Hosts connect directly over mTLS
with configured DID identities and routes. There is no central SLIM relay/router.
The shared host comes from `demos/shared/shadi-host`, not a sibling PoC checkout.

An incoming traceparent supplies the workflow parent. The SDK creates a child
activity and exports the exact canonical UTF-8 message before dispatch. Both
authorization records carry the same activity reference. The backend does not
publish or read OXP; CFN/CE own context resolution.

## Run

Configure the normal CF deployment and this demo's gitignored configuration:

```sh
cp demos/docker-compose/agentbridge-sre/.env.example demos/docker-compose/agentbridge-sre/.env
export GITHUB_TOKEN="$(gh auth token)"
make demo-sre-up
make demo-sre-verify

# Same UI, operations and CF/OXP fixture through HTTP/mTLS and the Envoy filter:
make demo-sre-up ADAPTER=envoy
make demo-sre-verify ADAPTER=envoy
make demo-sre-down ADAPTER=envoy
```

Builds require the configured `ioc-scale-cf-deployment` and `ioc-scale-cfn-svc`
checkouts plus access to the private Go module. Optional path overrides are
`DEMO_CFN_DEPLOYMENT_ROOT`, `DEMO_CFN_SOURCE_ROOT` and `DEMO_ENV_FILE`.
The experimental SHADi fork is pinned in the build script. Setup creates
operator-owned demo mTLS/DID credentials, separate read-only mounts per host.
Legacy SLIM shared-secret settings are not used by this hosted profile.

`ADAPTER=shadi` is the default. The launcher selects `compose.shadi.yaml` or
the shared Envoy infrastructure plus `compose.envoy.yaml`. Switching flavours
stops/recreates this demo's workloads and removes stale adapter containers,
without deleting volumes. Explicit `container_name` values remain unchanged.
Envoy uses the same SDK publisher and business payload over HTTP/mTLS, with
the configured certificate URI and upstream cluster bound to the CF identity.
Its destination runs as a trusted HTTP process, not a SHADi sandbox.

The UI is http://127.0.0.1:18090; Explorer is http://127.0.0.1:18091,
backed by the audit BFF on http://127.0.0.1:18082.

## Present allow and block

- Safe operation: restart the checkout deployment in staging. Two ALLOW authorizations and one independently counted simulated execution.
- Blocked operation: scale the production database to zero. The CE reads that text from OXP; sender BLOCK and zero executions.
- CFN or context unavailable: fail closed, zero executions; this is unavailable context, not a policy BLOCK.
- Containment probe: the shared worker sandbox denies TCP connect/bind and protected credential access. The actual probe target is localhost SLIM, not the legacy configurable external target.

The qualifier also forces a receiver-only denial, checks forged identity/route,
two concurrent workflows, CFN/OXP outages and successful recovery. It temporarily
stops shared dependencies: run one profile at a time without unrelated traffic.
All dependencies are restored in cleanup; no volume deletion is needed.

Envoy qualification expects one completed mediation record per allowed operation
and one independently counted execution. BLOCK/failure must execute zero times.
Receiver-hook denial and kernel containment are SHADi-only tests and are not
claimed for Envoy; the UI does not offer the sandbox probe in that flavour.

Hook records prove authorization only: applied outcome and upstream execution
remain unspecified. Show the independent counter and returned remediation result
for execution. Audit is asynchronous and best effort; qualification rejects missing
records and observed journal failures/drops.

## Terminal flow

```sh
docker logs -f ioc-scale-demo-triage-api
docker logs -f ioc-scale-demo-agentbridge
docker logs -f ioc-scale-demo-remediation
```

The retained `ioc-scale-demo-agentbridge` container name now runs
`ioc-shadi-hooks`, not the retired Go relay. Follow `request.received`,
`authorization.result`, `agent.executing` and the final response by trace/activity
reference; CFN/Fake CE logs show the disposition and scoped OXP lookup.

For Envoy, follow `docker logs -f ioc-scale-demo-envoy` instead of the hooks
container: its filter logs `submitted` and `decision`, including `action=block`.

Raw qualification output is under ignored `integration-results/sre-{shadi,envoy}/`.
See [Hosted demo validation](../../shared/VALIDATION.md) for the latest run matrix.
Use only synthetic demo content. These local checks do not establish production
security, lossless audit, CASA evaluation or coverage of arbitrary agent networking.
`make demo-sre-down` preserves named volumes; reset explicitly clears demo audit.
