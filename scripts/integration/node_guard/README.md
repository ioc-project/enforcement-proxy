<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Disposable native campaign

These are opt-in test fixtures, not a production installer or release qualification.
`native_campaign.py` uses a synthetic CF gRPC service and independent destination
counters. It requires a separately authorized disposable Minikube cluster and
canonical operator adoption; it never creates a cluster or changes a kubeconfig.
The campaign leaves the lab running for inspection.

## Prepare the isolated lab

Use a unique profile and a private kubeconfig. Pass both the kubeconfig and context
to every Kubernetes/Helm command, and the profile to every Minikube command.
Do not reuse a cluster containing real workloads. The exercised platform is
Kubernetes 1.35.1, containerd 2.2.1, Calico 3.31.3, Istio 1.30.2 revision `noa`,
Linux arm64, 2 CPUs and 4 GiB memory. Install Istio CNI before the node guard.
Select an explicit guard-supported CNI chain version: 0.4.0, 1.0.0 or 1.1.0.
Calico's default 0.3.1 must be changed in both its ConfigMap and the actual selected
node conflist. Record the before/after chain. Never remove containment from a
running adopted workload.

Build trusted local Linux artifacts from the current checkout with already cached
private dependencies; the fixture does not require fetching private credentials:

```sh
# Run in backend; choose an absolute disposable build directory first.
export GOTOOLCHAIN=go1.26.11 GOMAXPROCS=2 GOFLAGS=-p=2
export CGO_ENABLED=0 GOOS=linux GOARCH=arm64
go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$BUILD_DIR/ioc-node-guard" ./cmd/ioc-node-guard
go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$BUILD_DIR/ioc-operator" ./cmd/ioc-operator
go build -trimpath -buildvcs=false -o "$BUILD_DIR/ioc-proxy-entrypoint" ./cmd/ioc-proxy-entrypoint
go build -trimpath -buildvcs=false -o "$BUILD_DIR/fixture" ./tests/fixtures/nativeguard
```

Package the guard with Python, iptables, and the current
`deployments/node-guard/install.py` at
`/usr/local/libexec/ioc-node-guard-install.py`. The local base built from this
folder's `Dockerfile` has the required tools. Match the canonical stripped guard
build and the chart's 192 MiB installer memory limit. Package the operator binary
on the local trusted Debian base. Package `/fixture` on the local Python base so
`kubectl exec ... python3` can read local counters and send unprivileged probes.

Build the derivative proxy from the exact qualified base pinned by
`scripts/integration/istio_trace_bridge_e2e.py`; copy the compiled dispatcher to
`/usr/local/bin/ioc-proxy-entrypoint` and use that entrypoint, as in
`deployments/docker/Dockerfile.ioc-protected-proxy`. Use the actual local Go/Wasm installer
artifacts; record the Go filter and Wasm checksums. Do not claim that the fixture
itself provides release ABI qualification.

Load each local image with `minikube -p "$PROFILE" image load --daemon=true TAG`.
Read its actual **manifest** digest from the dedicated node's
`sudo ctr -n k8s.io images list`, then register and verify the immutable alias with
`ctr images tag` and `crictl inspecti`. A Docker image configuration ID is not a
manifest digest. Use immutable references in the release and CNI trust lists.
Keep exact tags/digests in the ignored evidence manifest, not in reusable source.

## Enroll only synthetic workloads

Use separate operator and workload namespaces. Label the workload namespace for
the selected Istio revision. Create three single-replica Deployments/Services:

- `cf`: fixture image with `ROLE=cf`, gRPC port 50051, injection disabled, outside
  the canonical workload list. `/tmp/block` switches allow to block.
- `caller`: fixture image with `A2A_HTTP_URLS` mapping `peer` to the receiver's
  local Service HTTP URL on port 8080.
- `receiver`: fixture image, HTTP port 8080 and a UDP counter on port 18080.

Give each Deployment its own ServiceAccount with automount disabled. Application
containers use UID/GID 10001, `runAsNonRoot`, dropped `ALL` capabilities, no
privilege escalation, a read-only root filesystem, and only an emptyDir at `/tmp`.
Do not add application host mounts, control sockets, API tokens or privileges.
Keep original injection disabled until the canonical operator owns adoption.

Generate a disposable Ed25519 signing key in a private local directory. Store the
base64 ASCII representation of its 32-byte seed in the same-namespace Secret key
`seed`; put only the base64 32-byte public key in the release bundle. Do not log,
commit or copy private keys or kubeconfig credentials into evidence.

Install the repository chart with explicit workload namespace selection,
`nodeGuard.enabled`, immutable guard image, signing Secret, exact conflist,
qualified derivative proxy in `transportImages`, Go/Wasm/guard installer images,
and approved DNS Service **and endpoint** IPs in `dnsIPs`. A running installer
must become ready before enrollment. Its plugin JSON uses `dnsIPs`, because
`dns` is reserved by the CNI specification. The CNI sets and checks namespace
`net.ipv4.tcp_fastopen=0` before issuing a signed proof.

Create a test-only release ConfigMap with exact proxy/Go/Wasm/guard references,
Wasm SHA256, public signing key, Istio/Envoy versions and a clearly marked
`TEST-ONLY` release ID. `abiQualified: true` here is an explicit fixture input,
not evidence of production promotion. Configure plaintext synthetic CF with
`development.allowInsecure=true` and an existing synthetic telemetry provider;
this fixture does not implement or claim a real OXP/CFN tracing pipeline.

Finally publish canonical identity input through the operator catalogue:
`mas_id: fixture-mas`, with exact Kubernetes Deployment references for caller
`agent_id: fixture-source` and receiver `agent_id: inbound-allow`. The operator
must discover topology and generate profiles, enforcement resources, private
helper/tools mounts, signed startup barriers and activation state. Do not author
handmade business routes or force a binding's status to qualified.

## Run and inspect

Wait for exactly one adopted caller and receiver Pod, each with all three
containers ready, and matching qualified bindings. The driver rejects an
unadopted one-container application. Run from the repository root:

```sh
python3 scripts/integration/node_guard/native_campaign.py \
  --kubeconfig "$LAB_KUBECONFIG" --context "$PROFILE" \
  --namespace "$WORKLOAD_NAMESPACE" --crash-cases \
  --output "$EVIDENCE_DIR"
```

An optional independently instrumented hostNetwork TCP/UDP sink can be included
with `--node-sink-namespace`, `--node-sink-pod`, `--node-tcp-port` and
`--node-udp-port`. Its container is named `receiver`, writes `/tmp/counts.json`
with `tcp` and `udp` counters, and returns `ok` to a TCP payload. This campaign
used the dedicated synthetic SHADi platform sink on the same disposable node.
The driver verifies sink liveness from the trusted CF fixture and then requires
no counter change for contained application probes. Without that option, node
endpoint probes have the narrower limitation of no independent node counter.

The driver reads `/tmp/counts.json` by exec, not application loopback HTTP.
It records CF references separately from receiver effects. It tests valid A2A
allow, CF block, unknown path/method, literal Pod IP, loopback backend, Envoy
admin, direct CF/node, UDP and QUIC. Crash cases stop the exact caller proxy and
helper containers through the dedicated node's CRI while application requests
continue; successful responses must match independent receiver effects and CF
calls. Each crash must have an observed denied window and successful recovery. The default post-crash recovery window is 30 seconds; `--recovery-timeout` can select a separately reported bound (up to 300 seconds). Each recovery records elapsed time and the selected bound. Keep failed shorter-window results when measuring delayed recovery; a later pass does not establish the shorter recovery objective.

For the missing-proof control, create a separate synthetic namespace outside CNI
selection. Copy the exact trusted wait init and downward receipt projection into
a Pod with an idle unprivileged application, but supply no signed receipt. Verify
its wait init runs while application `started=false`, `imageID` remains empty and
the application stays `PodInitializing`. Never simulate missing CNI by removing
protection below running adopted workloads.

Keep `summary.json`, exact commands, immutable image manifest, rendered fixture
objects, binding/Pod snapshots, relevant proxy logs/config dumps and kernel rule
readback under ignored `integration-results/.../native-kubernetes/`. State failed
attempts and incomplete cases explicitly. Do not report source/unit tests as live
platform success or synthetic CF behavior as real CF/CE/OXP/model qualification.

## SHADi IPC platform control

`shadi_campaign.py` exercises a selected synthetic trusted transport, exact signed
startup barrier, designated-group IPC and independent Pod/node/loopback receiver
counters in the same authorized disposable lab. The sole existing installer must
already select its namespace and immutable fixture transport image. It does not
install or reconfigure the CNI itself. See the
[2026-11-18 scope and evidence](../../../deployments/node-guard/README.md#evidence-and-qualification).
This is a synthetic transport/kernel control; Rust unit evidence is separate,
and it is not full SLIM/CFN/NOA qualification.

## Ownership and cleanup

The lab owner retains the unique profile, operator/workload/missing-proof
namespaces, Helm release, synthetic signing Secret, images and dedicated CNI
paths. Leave them running until cleanup is requested. On authorized cleanup,
stop adopted workloads first, stop the installer, restore only its reviewed
conflist backup and owned paths, then remove owned fixtures or the disposable
profile. Do not touch other contexts, profiles or the global kubeconfig.
