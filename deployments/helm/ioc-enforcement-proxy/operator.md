<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Installation controller

The controller owns automatic adapter setup for exact workload references in its
configured namespace scope. Set a stable `operator.installationID`,
`operator.workloadNamespaces` and controlled `operator.runtime` CF connection and audit-queue settings.
Envoy additionally needs qualified `operator.release.bundleConfigMap` and existing
`operator.istio.telemetryProvider`. External transport trust
remains an installation requirement.

Kubernetes leader election is scoped to `INSTALLATION_ID` inside the operator
namespace. Replicas of one installation must use the same ID; independent
installations must use different IDs and retain distinct resource names and
non-overlapping ownership. The lease name hashes the ID to a bounded Kubernetes-safe
name. This does not make the node guard multi-owner or change workload ownership.

Both shipped charts use `Recreate` and a Pod-template migration annotation
(`ioc.cisco.com/leader-election: installation-v1`). The annotation replaces the
legacy Pod even when its image reference remains `:latest`; use a qualified
version/digest for repeatable upgrades. This marker covers this migration, not
every future change to a mutable image tag.

**Crossing the legacy election boundary requires a maintenance window, including
Helm rollback.** An older chart restores its old rollout strategy and Lease;
`Recreate` in the new chart cannot protect that rollback. Suspend GitOps/automation
that could restart operators, then stop **every operator in the operator namespace**
before upgrading or rolling back across this boundary:

```sh
kubectl -n "$OPERATOR_NAMESPACE" scale deployment \
  -l app.kubernetes.io/name=ioc-operator --replicas=0
kubectl -n "$OPERATOR_NAMESPACE" wait --for=delete pod \
  -l app.kubernetes.io/name=ioc-operator --timeout=180s
# Confirm no operator Pods remain, including custom/unlabelled deployments.
# Choose the verified-image restore procedure below before restarting.
```

**Rollback must restore a known legacy binary as well as its chart.** Helm reuses
the saved revision's manifest. A saved `:latest` image with `Always` can therefore
run today's binary with yesterday's unannotated ConfigMaps, leaving reconciliation
inactive. Never use plain `helm rollback` for such a mutable-image legacy revision.

While every operator remains stopped, obtain the exact historical chart archive or
checkout and review its historical values. Use a verified pre-migration operator
image digest, not merely an old-looking tag. For these charts, the image renderer
accepts `repository:tag@sha256:...`:

```sh
umask 077
helm get values "$RELEASE" -n "$OPERATOR_NAMESPACE" --revision "$REVISION" \
  --all -o yaml > "$LEGACY_VALUES"
# LEGACY_CHART is the exact old chart, not the current checkout.
# LEGACY_OPERATOR_DIGEST is sha256:<verified pre-migration image digest>.
helm upgrade "$RELEASE" "$LEGACY_CHART" -n "$OPERATOR_NAMESPACE" \
  --reset-values -f "$LEGACY_VALUES" \
  --set-string operator.image.repository="$LEGACY_OPERATOR_REPOSITORY" \
  --set-string operator.image.tag="${LEGACY_OPERATOR_TAG}@${LEGACY_OPERATOR_DIGEST}" \
  --wait
```

This creates a new Helm revision restoring the old chart with a pinned binary. Keep
the values file private; it may contain credentials. Inspect the rendered manifest
before applying and verify the running Pod image/build identity afterward. If the
legacy image or chart cannot be verified, keep the operators stopped and recover
those artifacts; do not guess or rely on the node's image cache. Direct
`helm rollback` is appropriate only when the saved manifest already pins the
verified legacy digest. See [Helm's saved-manifest rollback](https://github.com/helm/helm/blob/v3.16.3/pkg/action/rollback.go#L132-L176).

Do not restart another installation in that namespace while a legacy operator is
running: it watches all identity inputs and ignores installation ownership. Move
independent installations to separate operator namespaces before such a rollback.
Do not change installation IDs to upgrade. Existing fail-closed activation leases
may expire during this pause.

Each identity ConfigMap and generated MediationBinding carries
`ioc.cisco.com/installation-owner: <operator-namespace>/<INSTALLATION_ID>`.
Only that installation reconciles or writes status for it, even when workload
namespace scopes overlap. Conflicting assignments to the same Deployment still
fail closed when both inputs are valid; malformed foreign inputs are handled by
their owning installation and cannot suspend this one's bindings. If a source
name is reused by another installation, the previous owner retires only its own
verified bindings without touching the replacement input. The charts stamp their identity ConfigMaps; manually managed inputs
must carry the same annotation. Unmarked/foreign bindings are never adopted.

For existing bindings, while controllers are stopped, inspect the original source
ConfigMap/UID, workload owner and runtime epoch to establish their installation.
Annotate only individually verified bindings (and manually managed identity inputs):

```sh
kubectl -n "$WORKLOAD_NAMESPACE" annotate mediationbinding "$BINDING" \
  "ioc.cisco.com/installation-owner=$OPERATOR_NAMESPACE/$INSTALLATION_ID"
```

Never bulk-assign unknown bindings or overwrite another owner's annotation.
Unresolved bindings remain fenced; recover their ownership before resuming.

`operator.identities` maps protected ConfigMap names to entries containing:

- `namespace`: one selected workload namespace.
- `adapter`: `envoy` or enabled `openshell`.
- `identity`: literal shared canonical identity YAML/JSON.

The chart labels each object `ioc.cisco.com/identity-config: "true"` and preserves
identity bytes under `identity.yaml` in the operator namespace. Its other keys are
`namespace` and `adapter`. See
[example values](examples/automatic-identities.values.yaml). Supply existing MAS,
agent, MCP and external provider IDs once, with `workspace: default` and exact
`kubernetes:<namespace>/Deployment:<name>` references. Application connections
supply topology; no handwritten routes, display-name joins or registry reads occur.
An explicit empty workload array requests safe retirement, not bypass or data loss.

For native OpenShell, deleting a `MediationBinding` revokes admission and waits for
the gateway inventory, Sandbox CRs and remaining workload/supervisor Pods to confirm
retirement. Only then is this operator's finalizer removed. An unavailable client or
lost issued receipt blocks cleanup. Gateway/PVC/trust/client and recovery receipts
are retained; deletion does not restore direct application routing or delete data.
Before deleting sandboxes, the client rolls to administration-only mode so closed
forwarding tunnels cannot interrupt cleanup. Physical replacement retirement is
saved in the receipt and resumed before normal runtime publication on retries.

Protect catalogue writes from workloads. Scoped RBAC covers Deployments, Pods,
Services, EndpointSlices, credentials, generated adapter objects and binding
status. CA signing keys remain controller-only Secrets. Each runtime receives
only its own immutable public configuration and leaf credentials. Binding API
access uses a dedicated, nondefault, exclusive workload ServiceAccount and a
get-only Role selecting the exact binding resource name. The projected API token
mount belongs only to the protected adapter, never the application container.

When the chart manages the node guard, the operator waits for its DaemonSet
before starting reconciliation. A namespaced Role allows only a GET on the named
installer. The Pod template revision must match the intended guard settings and
workload namespaces. The rollout must be current, ready and available on every
eligible node. A four-minute wait bounds each startup attempt. Check the installer
if the operator stays unready. CNI runs on Pod creation, so restarting a waiting
init container cannot install a missing receipt. Existing Pods still need their
own valid signed receipts.

The controller stages a generation, coordinates workload recreation, checks actual
Pod/owner/endpoint and adapter receipts, and publishes matching activation state.
For Envoy outbound identities, the operator first qualifies the transport
and writes the local grant to the profile ConfigMap. Before reporting `Active`,
it uses the existing Pod exec permission to run `/usr/bin/cat` in each
`istio-proxy` container and compare `/etc/sidecar/profile/local-workload.json`
with the current grant. The proxy image must provide that executable. A missing,
unreadable or stale projection keeps the binding unqualified. Inbound-only
workloads do not need a local identity file.

A 30-second validity lease bounds stale operation. Runtime readers poll the exact
protected binding asynchronously, keep a monotonically bounded local gate and
check it before effects. Cached configuration and eventual projected ConfigMaps
cannot renew this gate. Invalid input, observation gaps, conflicting declarations
or incomplete coverage suspend admissions; `Active` is not CFN membership proof.

The chart optionally owns the namespaced `MediationBinding` CRD, retained through
uninstall. Grant one Helm release ownership of an existing CRD; do not let several
releases create it. `operator.crd.create=false` uses the already-installed schema.
Runtime gate fields must be present in that schema or the API server will prune
activation state. The CRD is namespaced. Enabling OpenShell additionally grants
the fixed gateway ServiceAccounts the cluster reads and TokenReview permission
required by the official Kubernetes driver.

Offline Helm rendering and tests establish packaging/schema compatibility. They
are separate from live adapter, trust, CE semantics and failure-matrix acceptance.

## Experimental native OpenShell

Set `openshell.enabled=true`, explicitly acknowledge the installed Agent Sandbox
controller/CRDs with `openshell.agentSandboxInstalled=true`, and qualify the actual
CNI's enforcement of generated NetworkPolicies before setting
`openshell.cniQualified=true`. These values declare installation prerequisites;
rendering the chart does not test them. Supply immutable
`operator.runtime.OPENSHELL_CLIENT_IMAGE` (the operator's Kubernetes runtime target,
which packages the checksum-verified official CLI and Python tunnel helper) and
`OPENSHELL_MIDDLEWARE_IMAGE`. Gateway, sandbox runtime and supervisor default to
official v0.1.6 images pinned by digest. All five image references require digests.

The chart creates one fixed gateway ServiceAccount and sandbox ServiceAccount per
selected namespace. Official shared-workspace driver writes stay namespaced;
cluster permission is limited to TokenReview creation, nodes/namespace reads and
runtime/priority class reads. The operator never creates cluster-scoped grants.
Each source binding receives a gateway with retained SQLite lifecycle storage,
an administrative CLI/tunnel client and middleware. This PVC contains OpenShell
platform state and is separate from the volatile proxy audit queue.

Generated CA, leaf TLS, JWT signer and credential encryption key are persisted in
an immutable owner-validated Secret before runtime creation. Signing-key loss
requires recovery; the controller refuses to silently issue replacement trust.
Supervisor projections contain only the public CA. Client TLS belongs only to
the administrative client, signing private material only to the gateway, and
middleware TLS/public JWT trust only to middleware. Kubernetes-projected client
TLS is copied into private writable tmpfs at `/tmp/openshell-cli`; its official
CLI alias is `kubernetes`. Initial empty receipts support native administrative
exec before any forwards exist. Tunnels forward connections without making
authorization decisions.

Middleware uses a dedicated ServiceAccount with `get` access to its exact binding,
projected API token/CA and the actual Pod UID. Its generated activation reference
includes the binding UID, installation epoch and source generation. Canonical
identity and application topology determine middleware registration and routes;
there is no owner-authored UUID or route table. Supported native workloads are
bounded stateless Linux Deployments with explicit commands and exec readiness;
MCP requires one replica. Other semantics require explicit qualification.

The node runtime must support `supplementalGroupsPolicy: Strict`; verify
`status.features.supplementalGroupsPolicy` on the selected nodes. The NOA qualification's
Docker/CRI profile reported no support; its separate containerd profile reported support.
Do not weaken the generated sandbox policy to accommodate an incompatible runtime.
A selected source may be staged at zero replicas with the explicit Deployment metadata
annotation `ioc.cisco.com/openshell-replicas` declaring its desired native count.
An ordinary zero-replica source without this intent stays inactive; an unowned staged
source cannot claim a prior binding UID. The controller claims it without ever
starting its original application process.
Before releasing processes, the controller qualifies all native policies and boundaries,
then waits for declared MCP control dependencies to become ready before starting their callers.

For custom CF mTLS, `operator.runtime.OPENSHELL_CF_TLS_SECRET` names an existing
Secret in each selected workload namespace with `ca.crt`, `tls.crt`, `tls.key`.
Only middleware mounts it at `/run/cfn-tls`. Set the corresponding shared
`CF_ENFORCEMENT_TLS_*_FILE` paths to those files. Audit delivery remains best
effort and does not gate activation. The pinned CFN contract supports middleware
authorization and linked response records. Named local native campaigns establish scoped
CFN readback evidence; release-profile audit qualification remains under `hck.2`.
`AuditCFNReachable` is explicitly `Unknown` after qualification because this controller does not
probe that endpoint; schema support is separate from live CFN audit readback evidence.

<a id="native-qualification-2026-11-10"></a>

### Native qualification — 2026-11-10

The implementation follows the [official v0.1.6 Kubernetes driver contract](https://docs.nvidia.com/openshell/v0.1.6/how-it-works/sandboxes/runtimes#kubernetes-driver).
The `dev` documentation describes a moving target; driver, CLI and image versions remain
explicitly pinned for this implementation.

An isolated `ioc-openshell-kubernetes` Minikube profile (Kubernetes v1.35.1, containerd,
Calico, Agent Sandbox controller and upstream OpenShell Helm v0.1.6) passed:

- Authenticated mTLS gateway access and `gateway info`: healthy, exactly one `kubernetes`
  driver reporting version `0.1.6`.
- Native sandbox start, bounded non-interactive `/bin/echo` execution and stop through the CLI.
- The operator's real `native.Observer.Physical` check against the Sandbox CR, workload/
  supervisor Pod identities and containment, runtime generation and NetworkPolicy provenance.
- CNI behavior in the sandbox namespace: a temporary probe connected to the gateway Service,
  could not connect under a selecting deny-egress NetworkPolicy, and connected again after
  policy removal. Both temporary resources were removed.

The upstream smoke workload used `python:3.12-slim-bookworm` and the upstream supervisor
`ghcr.io/nvidia/openshell/supervisor:0.1.6`. This establishes the driver/resource contract;
it does not qualify those mutable tags for installation. Its existing sandbox policy used
Landlock `best_effort`; this smoke does not qualify the operator's `hard_requirement` policy.
The Docker Desktop host limitation is recorded in the
[CFN ingestion qualification](../../../qualification/docker-compose/noa/openshell/README.md).
The public operator configuration
continues to require immutable image digests. This run does not establish an end-to-end
controller migration with live CF policy decisions, audit receipt delivery or production readiness.

#### Operator-generated resources: follow-up qualification, 2026-11-10

A separate disposable Minikube profile used Kubernetes v1.35.1, containerd, Calico
and Agent Sandbox v1.0.10. The production reconciler generated its own gateway,
client, middleware, trust and native sandbox from a single stateless Deployment:

- Gateway and client became Ready using the pinned v0.1.6 CLI/images. The gateway
  configuration used a regular-file `subPath` mount; the client healthcheck accepted PID 1.
- The binding reached `Active` after native physical checks. Native sandbox exec
  returned the expected marker and the routed Kubernetes Service returned HTTP 200.
- Native labels stayed within Kubernetes' 63-character limit, while the receipt
  retained the full configuration hash. The activation lease remained bounded by
  the beginning of qualification, not a timestamp after the native checks.
- Source and binding deletion revoked the grant, removed the native Sandbox and
  workload/supervisor Pods, and released the finalizer. The administrative client
  remained Ready after deletion; the gateway/PVC and recovery material were retained.
- `AuditSchemaSupported=True` reported the existing CFN middleware variants, without
  pretending that an unavailable CF endpoint was reachable.

This fixture had no mediated business routes and deliberately used an unavailable
CF endpoint. It qualifies generated provisioning, native service routing and
retirement, **not** live CF allow/block decisions or end-to-end audit delivery.
The existing real Kubernetes API/cache/watch/RBAC lifecycle test passed on retry;
earlier loaded runs timed out waiting for synthetic partial-rollout status. The
unchanged `main` comparison also passed. This timing sensitivity is not an
end-to-end Envoy or CF result.

The repeatable opt-in suite is
[`backend/tests/integration/openshell/native_test.go`](../../../backend/tests/integration/openshell/native_test.go).
Against an existing client Pod with protected gateway credentials and a running disposable
sandbox, set `KUBECONFIG`, `TEST_OPENSHELL_KUBECONTEXT`, `TEST_OPENSHELL_NAMESPACE`,
`TEST_OPENSHELL_CLIENT_POD` and `TEST_OPENSHELL_SANDBOX`. Optional CLI path/gateway alias
overrides are `TEST_OPENSHELL_CLI_PATH` and `TEST_OPENSHELL_GATEWAY`. Enable the physical
subtest with the expected `TEST_OPENSHELL_GATEWAY_ID`, `TEST_OPENSHELL_SANDBOX_IMAGE`
and `TEST_OPENSHELL_SUPERVISOR_IMAGE`. Run from `backend`:

```sh
go test -count=1 -v ./tests/integration/openshell
```

The topology regression suite keeps API-managed Service metadata for recovery while excluding
it from desired-generation hashes. Its fake API uses server-side field ownership and returns
managed fields, matching the metadata lifecycle rather than assigning server-owned fields in
an ordinary update.

### Controlled controller/CFN qualification — 2026-11-10

A subsequent isolated controller campaign on the same Kubernetes profile passed with
Landlock ABI 8 and the generated `hard_requirement` policy. Three original Deployments
were quiesced by the controller and replaced with admitted native sandboxes; their Services
were steered through the generated client tunnels. The final binding remained `Active`
across fresh observations. Runtime images and source workload images used digest references.

With a real, isolated CFN, management service, demo CE and fresh CF-owned storage:

- An A2A ALLOW returned HTTP 200 and incremented the destination's independent message
  counter exactly once.
- A second canonical sender received a CFN BLOCK/HTTP 403; its message never incremented
  the destination counter.
- Independent CFN HTTP readback returned both committed middleware authorizations and
  the ALLOW's linked HTTP 200 response observation, with the exact registered MAS/member
  identities and original trace/span pairs.
- Replacing the runtime generation exercised controller-owned retirement and recreation.
  Recovery used an administrative client without application forwards; its durable retirement
  phase survives requeues and controller restart.

This campaign uses controlled identity-only CE rules, not OXP/content-policy qualification.
CFN transport explicitly used the local-development plaintext setting; gateway/client mTLS
and middleware TLS/JWT authentication stayed enabled. It does not establish production,
full external-onboarding/adapter switching, or the complete outage matrix. The earlier
Docker-specific host finding above is historical and does not describe this profile's ABI 8.
Local evidence is retained under ignored
`integration-results/openshell-kubernetes-controller-20261110/evidence.json`, with raw
independent CFN readback in `cfn-audit-raw.json`; these files contain disposable test identities.

## Configuration updates

Atomically replace the protected identity input or installation policy. The controller revokes
old admissions before applying a replacement, propagates the identity envelope and generated
artifacts, rolls affected workloads and qualifies current owners, endpoints and native adapters.
A replacement Pod receives no inherited grant. Runtime gates check the generation and bounded
lease before authorization and before effect; observed revocation invalidates held ALLOW results.
There is no manual profile or administrator-approval path. Removing the final identity member
retires its binding while retaining interception and application data.

## Istio transport correlation

Generated Istio chains use preserve-mode Wasm, the native active-span header bridge, the Go
filter and router in that order. The bridge exposes the HCM's active trace/span IDs to Go;
Go consumes and strips its internal headers. The router injects the actual tracer carrier.
Native Observe activity references remain application-owned and distinct from this transport
correlation. Select the qualified telemetry provider and release bundle; generating the chain
does not establish a new live continuity measurement.

Audit delivery goes directly to CFN. `AuditCFNReachable` is diagnostic and does not gate
admission or activation; failed delivery retries in bounded volatile memory, with possible loss.

## Native node containment prerequisite

New Envoy release bundles require `nodeGuardImage` and the installation's public
`nodeGuardPublicKey`. Enable one administrator-owned `nodeGuard` installer for the selected
namespaces, with an existing signing Secret and exact CNI conflist. The generated trusted
helper requires NET_ADMIN; application containers do not receive it. Use the qualified proxy
derivative so Istio validation dispatches normally and runtime proxy starts under the supervisor.
See [installation and evidence](../../node-guard/README.md).
These prerequisites are not retroactively qualified by the historical campaigns above.
