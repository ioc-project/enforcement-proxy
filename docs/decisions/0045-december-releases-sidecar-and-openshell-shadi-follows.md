# 0045 — December releases Sidecar and OpenShell; AgentBridge runs on OpenShell and SHADi follows later

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-11-03, by Jean (`jdiaconu`). The release date stays **2026-12-15**.
This records the selected delivery scope; no OpenShell adapter exists on main and no
implementation or runtime verification is claimed.

**Amends:** [0035](0035-proposed-delivery-sequencing.md)'s December flavor set and delivery ownership;
[0041](0041-shadi-sender-verifier-replaces-slim-relay.md)'s delivery timing only — the SHADi sender
design stays accepted and moves to a later release; [0023](0023-the-agentbridge-is-the-default-flavor.md)'s
December realization of the AgentBridge; [0007](0007-deployment-flavors.md),
[0017](0017-the-container-supervisor-mediates-transparently-only.md) and
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) for who implements the
non-Kubernetes runtime supervisor; [0044](0044-automatic-adapter-discovery-and-continuous-reconciliation.md)'s
SHADi reconciliation scope, which follows SHADi.

**Preserves:** [0012](0012-the-proxy-only-applies-it-never-decides-locally.md)'s apply-only proxy,
[0013](0013-allow-block-first-modify-and-inject-deferred.md)'s allow/block scope,
[0020](0020-fail-closed-is-the-default-posture.md)'s fail-closed default,
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)'s Go data plane,
[0036](0036-cfn-enforcement-contract-v1.md)'s enforcement contract and
[0040](0040-mas-lab-is-the-validation-venue.md)'s KPI venue.

## Context

Until this decision, the December lead was SHADi AgentBridge sender authorization. Its A2A part is
done on unmodified upstream SHADi. Its MCP part needs supported upstream extension work, which the
team is developing with the SHADi maintainers. That collaboration is progressing well, but it will
not complete in time for a December 15 release that includes both protocols.

NVIDIA OpenShell is a sandboxed runtime for autonomous agents. Its accepted RFC 0009 defines
supervisor egress middleware: before forwarding an admitted outbound HTTP request, the supervisor
proxy calls a registered gRPC service (`openshell.middleware.v1`: `Describe`, `ValidateConfig`,
`EvaluateHttpRequest`) and enforces its allow/deny result. That is the same shape as the SHADi
`AgentVerifier` integration — a synchronous pre-send hook in a trusted host that consults our
shared Go core — so the adapter work carries over. OpenShell's supervisor also owns the sandbox
network namespace and forces egress through its proxy, which is what the deferred proxy-owned
container supervisor (`df5`) was meant to build.

RFC 0009's v1 hook (`HTTP_REQUEST/PRE_CREDENTIALS`) runs only on HTTP/1.x requests the supervisor
terminates and parses. HTTP/2 and HTTP/3 (and therefore gRPC and SLIM), post-upgrade WebSocket
frames, `tls: skip` endpoints and opaque TCP/TLS are outside it. The contract is a research preview:
phase 1 permits plaintext middleware transport only with an explicit `allow_insecure` opt-in, and
phase 2 removes it as an intentional breaking change. Bodies are buffered up to 4 MiB; RPC timeouts
range from 10 ms to 30 s with a 500 ms default; `on_error` defaults to `fail_closed`.

## Decision

> **Factual correction - 2026-11-03:** The implementation target is official OpenShell v0.1.6,
> revision `ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47`, not the older RFC transport sketch above.
> It uses server TLS plus gateway-signed short-lived extension JWTs, with private CA bundles
> supported by `tls_ca_cert_path`; it has no middleware mTLS client authentication. Plaintext
> registration uses the explicit `allow_insecure_transport` exception and sends no JWT; it is
> not the packaged path. Response PRE_RETURN is a separate stream with best-effort terminal
> observations, not guaranteed delivery receipts. The selected integration advertises no
> WebSocket binding. See the [pinned contract and boundaries](../specs/openshell-middleware.md).
> This corrects upstream facts, not accepted protocol/release scope. The separate
> [LLM proposal](0046-proposed-december-llm-http-coverage.md) is not accepted.

The December 15 release carries three named deliverables:

1. **Sidecar** — Kubernetes/Envoy through explicit manifests, unchanged from ADR 0035.
2. **OpenShell** — a Go middleware service implementing `openshell.middleware.v1`. It is the
   non-Kubernetes runtime flavor and replaces the proxy-owned Go PID-1 supervisor, which will not be
   built. ADR 0017's transparent-only principle is retained: enforcement relies on OpenShell policy
   routing sandbox egress through its supervisor proxy, not on proxy environment variables.
3. **AgentBridge on OpenShell** — AgentBridge agents run in OpenShell sandboxes, and the OpenShell
   adapter replaces SHADi hosts as their December enforcement point. Committed coverage is **A2A and
   MCP calls that leave the sandbox as HTTP/1.x** and match the configured middleware selectors.

The OpenShell adapter:

- returns only `allow` or `deny`. It never returns replacement content or header mutations;
  modify/inject stay deferred under ADR 0013;
- allows only on an explicit CF allow. CF denial, timeout, error or an unsupported action returns
  `deny`. Packaged policy pins `on_error: fail_closed`, so a middleware outage also denies;
- requires authenticated, encrypted middleware transport. `allow_insecure` is permitted only in a
  disclosed local fixture and never in release packaging;
- reuses the shared CF client, decision logic, deadlines, capture policy, journal and mediation-core,
  following the `backend/internal/adapters/shadi` pattern; it allocates the registered value
  `ioc.adapter=openshell_middleware` through the metadata registry;
- surfaces block as OpenShell's platform-owned denial of the request. That is the explicit denial
  form the supervisor never specified (`x8v`), subject to qualification of what the caller observes.

**SHADi is postponed to a later, undated release.** Its sender hosts, verifier, images and tests stay
on main unchanged; they are not December release claims and do not count toward its coverage.
SHADi joins a later release once the MCP support developed with the maintainers is available in a
supported upstream revision, with renewed CF/OXP qualification of A2A and MCP.
Group-channel, hosted and SHADi containment modes follow SHADi.

## Coverage and exclusions

The December KPI denominators are Envoy HTTP and OpenShell-mediated A2A and MCP, reported per
flavor and protocol. Excluded and disclosed, not counted as covered: SLIM transport and any
HTTP/2/gRPC traffic, WebSocket frames after upgrade, `tls: skip` and opaque TCP/TLS endpoints, hosts
outside the middleware selectors, agent-to-LLM routes, supervisor-era assumptions and all SHADi
modes. OpenShell placing the hook does not prove the selected set is complete; enumerated items and
independent upstream counts do.

## Qualification gates

- Pin an OpenShell revision or release that contains supervisor middleware, and record the
  research-preview compatibility risk and the phase-2 transport change.
- Bind MAS, source and destination identities from authenticated OpenShell sandbox context and
  middleware registration, not from application-asserted headers.
- Supply the activity trace/span references the reference-only submit requires (ADR 0036), or deny
  when they are missing.
- Set the binding timeout to cover the configured CF deadline; define over-cap body behavior as a
  denial.
- Run real CF allow/block/outage with independent upstream effects, expected audit evidence and
  measured latency, and the MAS-Lab KPI run, before claiming the December bar.

## Consequences

M8 (`58t.7`), release profiles (`vpf.1`) and KPI item sets (`58t.9`) change from SHADi to OpenShell.
A new OpenShell epic and research-preview risk are tracked in Beads; the SHADi AgentBridge epic
(`02j`) is deferred and the container supervisor epic (`df5`) is superseded. SHADi upstream risks
(`8gt`, `t5u`) no longer gate December. NVIDIA OpenShell becomes a project dependency, with
Corentin owning delivery and the upstream relationship; Jean keeps shared-core/security review
and Rafael API/audit review. Historical ADRs keep their text and receive dated pointers here.
