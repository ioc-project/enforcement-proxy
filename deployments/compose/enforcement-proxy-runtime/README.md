<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC Enforcement Proxy installation runtime

The [setup CLI](../../../cli/README.md) bundles a versioned copy of this runtime
for image-based MAS enrollment. This guide documents direct use from a source
checkout; application Compose files and canonical identities remain owner inputs.

This folder has one Compose recipe for the controller, generated Envoy, SHADi or OpenShell
components. Adapters send audit directly to CFN through bounded volatile queues. The recipe
has no local database, audit server, BFF or frontend. It contains no handwritten routes,
host lists, mock upstreams or runnable identity defaults.

1. Copy `identities.yaml.sample` and `integration.env.sample` beside the
   application's existing Compose files. Fill the exact local workload references
   and canonical MAS/agent/MCP/provider IDs in the identity artifact. Workspace is
   always `default`; unchanged identity examples cannot activate.
2. In the installation env select `RUNTIME_ADAPTER=envoy|shadi|openshell` and
   `RUNTIME_IDENTITY_FILE=identities.yaml`, then configure CF connection settings and
   image policy. Those control values are literal data; they are never sourced
   or evaluated. `RUNTIME_IMAGES=local|pull` owns image acquisition policy.
3. Run the reusable launcher from the application directory with `RUNTIME_ENV`
   selecting that env file. Existing native `COMPOSE_FILE`, `COMPOSE_PROJECT_NAME`
   and `COMPOSE_ENV_FILES` settings select the application's normal Compose
   context. The first file determines the native project directory. Absolute
   paths are appropriate when invoking `make -C` from another repository.

```sh
cd /absolute/path/to/application
RUNTIME_ENV="$PWD/integration.env" /absolute/path/to/proxy/scripts/runtime/run-enforcement-proxy-runtime.sh up
# Or use the repository Make entry point with an explicit native file.
make -C /absolute/path/to/proxy dev action=up build=false \
  COMPOSE_FILE="$PWD/compose.yaml" RUNTIME_ENV="$PWD/integration.env"
```

The launcher validates the actual Compose project before deployment mutation and
adds this folder's reusable component recipe exactly once. The backend generates
all routes, clusters, credentials, identity settings and runtime paths. There is
no owner-authored setup JSON, registry lookup or display-name association.
The installation env and identity artifact remain authoritative and are re-read
on every backend snapshot. Image or transport prerequisites must already be
qualified; changing policy cannot implicitly build or pull artifacts during apply.

The default private state root is `.ioc-runtime` beside the installation env.
Set `RUNTIME_STATE_DIRECTORY` to one stable private root to enroll several
Compose projects into a shared supervisor. A stable local installation identifier
is derived from the native project directory and env path, independently of MAS
IDs; `RUNTIME_INSTALLATION_ID` optionally supplies that local identifier. Normal
`up` enrolls/updates only its context and leaves unrelated workers running.
Docker names the operator `ioc-enforcement-proxy-operator-<scope>`.
For an operator owned by one application stack, set `RUNTIME_CONTROLLER_NAME`
and `RUNTIME_CONTROLLER_PROJECT` in its protected installation env to select the
container name and Compose group. These values are fixed for that private state
root; a shared supervisor retains its single selected name and group across MAS.
Kubernetes uses `ioc-enforcement-proxy-operator`; `fullnameOverride` selects its prefix.
Long prefixes are shortened to keep RBAC names valid. Controller installation state and
credentials retain their installation scope.
`down` explicitly unenrolls that context and waits for retirement without deleting
application data. When an env file is shared by several projects, run `down` from
the exact application directory or pass its native `COMPOSE_FILE`; ambiguous
scope is rejected. Inspection, logs and explicit retirement remain available if
the source env is missing or malformed. If a custom state root cannot be read
from that file, pass `RUNTIME_STATE_DIRECTORY=/known/private/root` for those
recovery actions; the captured inventory defines the removal scope.

The supervisor inventory and compiled setup descriptors are private generated
state. Do not author or edit them. They preserve all enrolled contexts across
controller restart, including explicit removals; invalid source reads suspend
admission without silently discarding the desired deployment. Changing the state
root requires deliberate recovery rather than moving it under a running writer.

Selected images must support `/bin/sh`, `/bin/sleep`, `/bin/readlink`, `/proc/1/stat`,
`/proc/1/ns/pid` and `/proc/sys/kernel/random/uuid`; this is the
supported POSIX integration, selected by the backend. Each application must also
provide a meaningful enabled healthcheck through its image or Compose service;
missing/disabled checks are rejected rather than remaining Prepared indefinitely.
The controller generates adapter probes, including receiver staging probes, and
waits for real application readiness before activation. The controller pins actual
image IDs and creates internal replica slots, private host IPC and per-slot
credentials. A protected startup fence holds each new process until its actual
Docker ID, private PID namespace, PID 1 start time and fresh process nonce are qualified.
The backend owns a private nonce tmpfs and rejects conflicting native mounts. Shared network
namespaces are supported where qualified; host/shared PID namespaces are rejected. Replicas retain their declared
logical identity. Unsupported shared-namespace or fixed-IP scaling stays inactive.

Startup releases the verifier and MCP backends before their server hosts, then MCP
client IPC hosts, application receivers and remaining senders. Each stage must become
healthy with the same qualified process identity before the next stage is released.

Existing SHADi wrappers declare `SHADI_HOST_SERVICE`, optional
`SHADI_RECEIVER_SERVICE`, `SHADI_MCP_HOST_SERVICE` and source `SHADI_MCP_TOOLS`.
A2A uses existing `A2A_HTTP_URLS`; MCP uses `MCP_SERVER_URL`. The controller generates
all trusted host/peer/verifier configuration for the supported application integration. Provider/LLM traffic remains outside the
native SHADi coverage.

The public Docker launcher runs the existing controller in the qualified
`docker-runtime` operator image on Linux and Docker Desktop. It needs no host Go
or Cargo toolchain. The image includes the real pinned SHADi identity helper and
Docker/Compose tooling. Its image follows `RUNTIME_IMAGES`, registry and operator
tag policy; `OPERATOR_DOCKER_IMAGE` supplies an explicit qualified reference.

Authoritative enrollment, supervisor state, signing material, generated artifacts
and control files live in one persistent native Docker named volume. The launcher
inspects the daemon's mountpoint and uses that same path inside the controller and
runtime mounts. Generated private host files contain only a nonsecret locator and
controller recipe; do not edit them. Docker Desktop host-shared output is unsuitable
for control renewal: qualification observed transient missing paths during atomic
rename. Native-volume renewal and restart/persistence probes avoid that host-share
boundary while preserving immediate fail-closed behavior on actual loss.

The launcher initializes a new empty volume for a nonroot controller, discovers
the actual socket group, and checks existing volume ownership and daemon identity.
Inputs are directory-mounted read-only, so atomic owner-file replacements remain
visible. The default authorized input namespace is the parent of the private host
state root; keep shared MAS projects within that installation namespace to enroll
without changing the controller mount scope. Additional initially selected input
roots are derived from native Compose and trust paths. Only the controller receives
the Docker socket and signing key. `OPERATOR_UID`/`OPERATOR_GID` optionally select
platform ownership; those IDs must read protected inputs. Preserve restrictive
permissions rather than making inputs or state world-readable.

Normal `down` retires only the selected context and retains the native volume,
application data and other MAS. Retirement can restart a stopped owned controller
even after source inputs disappear. Missing/corrupt initialized enrollment is a
recovery error; it never becomes an empty desired inventory. Keep the volume and
private locator together during deliberate recovery. Kubernetes uses Helm and its
own protected identity ConfigMaps, independently of these Docker inputs.

Offline Compose/Helm rendering and unit tests establish input compatibility.
Live adapter, trust, CF/CE and failure-matrix qualification is separate.

## OpenShell Docker Profile

This Compose profile uses OpenShell's Docker driver. Native Kubernetes setup is
documented in the [operator guide](../../helm/ioc-enforcement-proxy/operator.md#experimental-native-openshell).
The operator image packages upstream CLI v0.1.6 at
`ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47`, with fixed amd64/arm64 archive
checksums. No Go SDK or host OpenShell/Go/Rust toolchain is needed. The shared
operator image retains its existing SHADi identity helper; OpenShell starts no
SHADi host or verifier.

The installation supplies an HTTPS/mTLS gateway on the same Docker daemon, its
gateway JWT public key/ID, exact middleware registration and TLS trust. See the
commented `OPENSHELL_*` inputs in `integration.env.sample`. The CLI XDG root
contains `openshell/gateways/<gateway>/mtls/{ca.crt,tls.crt,tls.key}`. It is mounted
read-only and copied to private client tmpfs for upstream CLI last-used/cache
writes. The gateway's middleware registration must point at this installation's
TLS endpoint, use the configured audience and required request binding. New
installations should select separate ports; the recipe defaults to middleware
15091, leaving the standalone reference's 15090 untouched. Gateway bootstrap may
use an empty, inactive middleware registry; it must not invent sandbox UUIDs.

The controller resolves actual Linux images, commands and readiness probes,
removes the selected unconfined Compose originals without removing volumes,
creates real OpenShell sandboxes with deny-all egress and held startup, then
records the actual gateway-returned UUIDs. It generates immutable exact-target
middleware configuration and inspected fail-closed policies, confirms policy
admission, checks Docker `network=none` and private PID isolation, and releases
the applications. The common generation gate stays revoked until full physical
and application-readiness qualification. Restart, identity, scale and route
changes require replacement qualification; old held ALLOW results cannot gain
validity from a later lease. This bounds admission through middleware response
release, not a supervisor-side controller-proof check after ALLOW delivery.

Physical replicas share the supplied canonical identity but have distinct names
and gateway UUIDs. The initial bounded profile supports 1..64 replicas per
logical service, 128 total sandboxes and 512 native service forwards. HTTP A2A
and MCP destinations use controller-owned native OpenShell service tunnels with
bounded TCP fanout. Explicit IPv4 TCP Compose port publications are preserved as
ungated application ingress. HTTPS/HTTP LLM routes retain explicit provider IDs.
MCP `tools/call` is governed; only enumerated initialize/initialized/tools-list/ping
control operations bypass CF. Optional HTTP trace export requires a distinct,
gateway-resolvable telemetry hostname and never shares a business host selector.

Custom application mounts, network/PID sharing, fixed network addresses/aliases,
runtime/security overrides, unsupported dependencies and other unhandled Compose
features fail closed. Linux images must supply `/bin/sh`, `/bin/sleep`, the actual
application command and an effective healthcheck. This profile does not claim
arbitrary Compose compatibility or migrate application data into sandboxes.

Generated state remains under the common native named-volume installation root:
`generations/<generation>/` holds immutable planning input;
`openshell/<generation>/config.json` holds real UUID mappings and sibling generated
policies; private `openshell/receipt.json` records physical names/UUIDs, tunnels and
artifact digests. Applications receive neither the control volume, signing/client
keys nor Docker socket. Missing administrative-client state keeps retirement
pending rather than guessing ownership. Unit/packaging checks do not establish
live OpenShell kernel, gateway, CF or end-to-end qualification.

Custom CF trust/client file references are loaded inside the adapter. They must refer to files
readable in that workload. The generated SHADi Deployment and reusable Docker recipe do not
provide a dedicated CF credential projection input; setting host file paths alone does not
provision those files. Envoy preserves supported owner-mounted CF credentials. Default TLS
uses system trust; production custom-credential packaging requires separate qualification.
