# 0049 — Native node guard and proxy instance startup fencing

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

## Verification state

Implementation, source tests and isolated Linux kernel evidence are distinct from platform
acceptance. This decision does not promote a release bundle or establish full NOA/CFN or
live Kubernetes/OpenShell acceptance. Keep `jcry` open until the required platform evidence
exists. See [native guard installation and limits](../../deployments/node-guard/README.md).
