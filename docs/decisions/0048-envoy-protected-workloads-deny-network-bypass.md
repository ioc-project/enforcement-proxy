# 0048 — Envoy protected workloads deny network bypass

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific scope below. Its dated rationale/evidence remains
> historical; the supported adapters are Envoy and OpenShell. Other decisions in this
> record are unchanged except where separately amended.

**Status:** Accepted — 2026-11-18, by Rafael Silva.
**Amends:** [0044](0044-automatic-adapter-discovery-and-continuous-reconciliation.md)'s generated
Envoy deployment boundary. Automatic discovery and canonical identity ownership remain unchanged.
**Tracking:** `jcry`.

**Implementation amendment — 2026-11-18:** [ADR 0049](0049-native-node-guard-and-proxy-startup-fencing.md)
adds a mandatory native CNI receipt, closed kernel gate and trusted proxy supervisor.
The original native gap below is historical context; platform qualification remains separate.

## Context

A compromised agent can ignore rewritten SDK URLs, select another HTTP operation or open a raw
socket. Discovering supported connections does not prevent those alternatives. An HTTP filter
cannot enforce traffic that never reaches an HTTP connection manager. A revoked business lease
also cannot stop a process using an unconfined socket.

## Decision

Treat adopted application processes as untrusted. Trust the host/cluster administrator, controller,
qualified proxy/runtime and explicitly declared operational peers. Application processes cannot
administer the host, namespaces, routing, policies or protected adapter artifacts.

Generated Envoy HTTP profiles use immutable `unmatched_action: deny`. Selected business operations
are POST-only and retain peer identity, physical activation, CF and release checks. Unknown paths,
methods, upgrades, query-bearing targets and unknown/ambiguous JSON-RPC operations are denied
locally before CF/upstream. Omitted policy remains legacy pass-through and makes no protected
containment claim. Do not fabricate canonical IDs or activity references for unmapped denials.

Only explicit MCP controls, health checks, separate telemetry exports and the NOA public ingress
integration may bypass business CF. Bind them to exact methods, paths, native destination clusters
and configured source certificates. MCP bootstrap and operational controls can precede business
activation; they are intentional capabilities, not a claim that their content contains no data.

Docker Envoy adoption creates private, internal, isolated-gateway bridges per physical application,
including singleton instances. The trusted gateway joins them; applications lose their original
attachments and share no gateway namespace. MCP runs on its own bridge. Disable gateway namespace
forwarding/source routing. Qualify actual network IDs, driver/options, absent host gateway, exact
members/namespace associations and application privileges/mounts before releasing startup fences
and on renewal. Explicit trusted ingress peers are installation capabilities. Unsafe or unsupported
observation stops the affected applications as well as revoking business admission.

Native Istio adoption requires the existing protected CNI redirect and unprivileged Pod contract.
Replace both inbound and outbound opaque TCP forwarding fallbacks with an empty BlackHoleCluster.
Every active HTTP manager must contain the protected Go chain, except the pinned fixed local
Istio health/metrics listeners. Reject unknown network extensions. A binding-owned Egress
NetworkPolicy admits TCP through the qualified redirect and UDP only to selected cluster DNS;
other UDP/QUIC is denied where Kubernetes NetworkPolicy enforcement applies. This policy alone
is not a TCP firewall. Refuse additional selecting
Egress policies and qualify the actual owned policy. A functioning NetworkPolicy CNI is mandatory;
node-local/external DNS and TCP DNS fallback are outside this profile.

Native containment remains conditional on administrator-qualified platform enforcement. Standard
NetworkPolicy does not isolate same-Pod or local-node traffic, and its API has no dataplane-ready
acknowledgement. This operator checks the policy object and active Envoy configuration; it does
not install a kernel/startup barrier that keeps application processes stopped until both have
converged. Protection from process start, local-node services and protocols outside NetworkPolicy
requires independently enforced platform controls and deployment-specific negative probes. The
new native profile is not qualified for that complete hostile-agent guarantee by this change.
See the [Kubernetes NetworkPolicy limitations](https://kubernetes.io/docs/concepts/services-networking/network-policies/).

Opaque application HTTPS remains unsupported by native Envoy content mediation and is blocked by
the TCP fallback policy. An unsupported provider must not silently receive full coverage. The
Docker gateway can originate verified upstream TLS after inspecting the application HTTP request.

## Consequences and verification

This does not protect against a privileged host/cluster owner or make CF semantic decisions local.
DNS, telemetry and public ingress remain explicit capabilities. No database, audit spool or proxy
query endpoint is introduced; technical controller state and credentials remain necessary.

SHADi sender authorization still assumes a trusted/cooperative host unless separately contained.
Its direct backend/provider paths do not acquire an agent-containment guarantee from this change.
OpenShell retains its independent native sandbox boundary and fail-closed middleware contract.

Unit/configuration tests and Docker isolated-network packet probes are separate evidence. The
Docker primitive probes are not a complete NOA/CF campaign, and no live Minikube campaign is implied
by this decision. Requalify the pinned platform before making deployment-specific acceptance claims.
