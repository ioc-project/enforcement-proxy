# 0049 — Native node guard and proxy instance startup fencing

> **Scope amendment - 2026-12-03:** [ADR 0051](0051-retire-shadi-flavor-for-oss.md)
> retires the SHADi/SLIM-specific support, setup and mappings described below.
> Those portions are historical; shared-core, Envoy and OpenShell decisions remain
> except where separately superseded. AgentBridge on OpenShell is not retired.

**Status:** Accepted — 2026-11-18, by Rafael Silva's instruction to implement node protection.
**Amends:** [0048](0048-envoy-protected-workloads-deny-network-bypass.md)'s native implementation gap.
**Amends:** [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md)'s optionality only for the new controller-generated native SHADi contained profile; legacy relay/Docker cooperation is unchanged.
**Tracking:** `jcry`.

## Decision

Install a chained node CNI before protected sandbox release. It enforces per-netns
IPv4/IPv6 INPUT/OUTPUT/FORWARD restrictions and signs exact-instance technical receipts.
An independently verified first init blocks missing, forged, stale or wrong-netns proof.
Namespace TCP Fast Open is disabled and checked, so SYN payload cannot bypass the
reserved-port reply fence. UID-remapped Pods are rejected until separately qualified.
A receipt alone cannot qualify an initially router-only Istio listener.

For Envoy, both transparent outbound and protected inbound listener access start closed.
A trusted per-Pod helper, with only NET_ADMIN, owns that gate. Its control socket and
installed supervisor executable are private to the helper/proxy. The qualified derivative
proxy image dispatches Istio validation normally and supervises the runtime proxy: close
and acknowledge before starting pilot-agent, then verify the actual strict filter,
opaque-denial and activation/profile generation before opening. Session loss or replacement
closes the gate. Qualify pinned pilot-agent exit semantics and Kubernetes injection on the
actual release. Application processes never receive the helper capability or control mount.

The native SHADi contained profile uses the same CNI/receipt/startup contract with no
application-initiated network exits. Trusted host UID/credentials and IPC are separate.
Direct providers and activity-export HTTP need explicit trusted mediation and are blocked
by this profile; source discovery and earlier SLIM allows cannot authorize them.

No business database, audit spool or user query API is introduced. Keys, receipts and
private readiness state are technical controller/runtime state. Root/node owners,
qualified transport artifacts and deliberate operational capabilities remain trusted.

## Implementation split (2026-11-18)

PR #396 delivers Envoy and shared node infrastructure. SHADi adapter integration,
UID/socket permissions and provider mediation are delivered in a dependent PR.
The decisions and historical combined-branch measurements below retain their scope;
this split does not claim a new live qualification.

## Verification state

On 2026-11-18, the disposable Kubernetes 1.35.1/containerd 2.2.1/Calico 3.31.3/
Istio 1.30.2 arm64 campaign passed 15 cases with synthetic CF and independent receiver
counters. Proxy and helper crashes showed denied windows and recovery; each receiver
effect had both outbound and inbound CF decisions. Missing signed proof kept the
application unstarted. A separate six-case native SHADi synthetic IPC/kernel control
passed direct Pod/node/loopback denials and trusted-host positive controls.

This closes `jcry`'s containment/boundary hardening scope. It does not promote a release,
establish full NOA/CFN/SLIM/OpenShell qualification, or add direct-provider mediation.
Those remain separate tracked work. New platform/artifact combinations require their
own qualification. See [installation and limits](../../deployments/node-guard/README.md)
and [reproducible controls](../../scripts/integration/node_guard/README.md).
