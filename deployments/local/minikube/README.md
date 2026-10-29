# Local Minikube

Runs the chart in Minikube against the CF stack from `ioc-scale-cf-deployment`, with the same defaults
and host ports as that stack's `enforcement/` flavors. Development only: plaintext CF, throwaway
certificates, local `dev` builds or explicitly selected published images. Never use these files for a release.

## Prerequisites

- That repository's stack running on this host (`make up` there). Minikube reaches it through the host
  address (the published `cfn-svc` gRPC port 9003, plaintext). Pods do not always resolve
  `host.minikube.internal` (the cluster DNS can lack the record), so the script resolves the host's
  address on the node and passes it as `proxy.cfAddress` before your `KUBERNETES_VALUES`. Set
  `KUBERNETES_CF_ADDRESS=host:port` to choose it yourself.
- For an allow, CF needs a registered MAS and a CE that knows it, and the route in `sidecar-spec.yaml`
  must use that MAS and agents. Demo CE evaluates identity rules and the evidence selected by each
  content rule. Content evaluation needs the corresponding SDK events and eligible OXP context;
  missing context can produce a CE denial. A CF `Unavailable` response fails closed with
  `trigger=cf_unreachable`. An unknown MAS is denied.
- A running Minikube profile, Docker, Helm, Python 3 and `openssl`. Local Go builds also need
  `GITHUB_TOKEN` for the private CF module; `images=pull` needs registry access through Docker instead.

## Run

```sh
make minikube-run                      # build, load, secrets, install, wait, then forward (Envoy)
make minikube-run adapter=shadi        # SHADi verifier instead
make minikube-run images=pull         # published enforcement images, no private-module builds
make minikube-run build=false         # reuse local images, load them, then deploy
make minikube-image-refs images=pull  # inspect final image references without Docker/cluster changes
make minikube-forward                  # only the forwards, e.g. in a second terminal: UI 9004, BFF 9005, Envoy 9010/9011/9012 or SHADi 9013
make minikube-status
make minikube-down                     # helm uninstall retains PVC, helper Secrets and namespace
                                      # KUBERNETES_PURGE=true explicitly deletes them
```

### Optional local operator

The operator is part of the proxy Helm chart, not a third adapter. Enable its
local build with the optional [operator.values.yaml](operator.values.yaml):

```sh
KUBERNETES_VALUES=deployments/local/minikube/operator.values.yaml \
  make minikube-run adapter=envoy images=local
```

This builds/loads `ioc-operator:dev` with `imagePullPolicy: Never`, alongside the
selected runtime. `build=false` reuses already-built local images. The default
local deployment remains operator-disabled when this overlay is not selected.
This overlay intentionally pins a local image; use deployment-specific values
instead when selecting published operator images.

Install Istio, the authoritative CASA CRD and the named telemetry provider first.
Create `ioc-qualified-release` in the release namespace using a qualified,
digest-pinned artifact bundle, then supply protected deployment profiles and
journal Secret references before annotating a MAS. The generated journal client
Secret can be referenced by profiles for workloads in this namespace; workloads
in other namespaces need their own authorized Secret. Update `workloadNamespaces`,
runtime addresses and Secret references when changing the default namespace or
service name. See the [operator guide](../../helm/ioc-enforcement-proxy/operator.md).
If pods cannot resolve `host.minikube.internal`, set
`operator.runtime.CF_ENFORCEMENT_ADDRESS` to the reachable host address as well;
the helper's automatic `proxy.cfAddress` resolution only configures the standalone runtime.

For an operator-only installation, also set `runtime.enabled=false` in the final
values and point `operator.runtime` at the existing runtime endpoints. The helper
then omits runtime image builds, Secrets and port forwards. Existing externally
provisioned binding CRDs require `operator.crd.create=false`.

Before uninstalling an enabled operator, complete hash-authorized de-adoption as
described in its guide. `minikube-down` does not perform that cleanup. The binding
CRD is retained by Helm, but deleting a workload namespace removes its namespaced
bindings. The PostgreSQL PVC has `helm.sh/resource-policy: keep`, so ordinary
uninstall retains it. Reinstall with the same release/namespace and reuse the
database Secret to recover the stored data. Existing releases installed before
this retention policy must first run `minikube-deploy` to update the stored Helm
manifest. The NOA demo's `down` differs by stopping only workloads, without uninstall.

### Optional MCP ingress guard

For a real MCP application colocated with Envoy, set `mcpIngressGuard.enabled=true`
in `KUBERNETES_VALUES`, supply its `application` container spec, and bind its HTTP
server to `127.0.0.1:8001`. Point `KUBERNETES_ENVOY_CONFIG` at a bootstrap whose
upstream uses that same loopback endpoint. The default nginx example on 8080 is
not an MCP server and leaves the option disabled.

The helper discovers the enabled init container from the rendered chart, then
builds or pulls and loads only the selected guard image alongside the existing
artifacts. Local defaults use `ioc-mcp-ingress-guard:dev`; published mode uses the
canonical GHCR image. See the [chart boundary and requirements](../../helm/ioc-enforcement-proxy/README.md#optional-mcp-ingress-guard).

`MINIKUBE_PROFILE`, `KUBERNETES_NAMESPACE`, `KUBERNETES_RELEASE`, `KUBERNETES_VALUES` (optional, applied
last), `ENFORCEMENT_PLATFORM` (build architecture, default this host's, as in the CF stack) and the host
port variables are the same names the CF stack uses. See `scripts/deploy/minikube-enforcement-proxy.sh help`.

[Shared image selection](../../images.md) defines `CF_REGISTRY`, `ENFORCEMENT_*_TAG`, complete image overrides
and `images=local|pull`. All local enforcement tags default to `dev`; published tags default to `latest`.
Persist image settings in the optional `.env` copied from `.env.example`, or set `KUBERNETES_ENV` to a
different literal settings file. `KUBERNETES_VALUES` is applied last for build, pull, load and deploy.
Pull mode fetches every final enforcement reference before loading any image or changing resources.
Digest-pinned references are acquired directly by the Minikube Docker engine through the host Docker
CLI, preserving their digest and using the host's registry authentication without installing registry
credential files or registry Secrets in the cluster. This requires a Docker-runtime profile. Local mode
reuses a pinned image already present in that engine and reports missing images before deployment.
Imported tags are also checked for presence.
Enforcement containers default to `imagePullPolicy: Never` after loading; explicit user values can override it.
After loading and installing, enforcement Deployments restart to pick up fresh images even when the tag is
still `dev` or `latest`; PostgreSQL storage is retained. Local deploy without a load uses normal Helm rollouts.

## Files

| File | Role |
|---|---|
| `values.yaml` | Common local `dev` defaults, `fullnameOverride`, CF address, capture size and redaction defaults, UI on |
| `.env.example` | Optional image mode, registry, tags and complete image selectors; copy to gitignored `.env` |
| `envoy.values.yaml` | Envoy only: an unprivileged nginx echo as the explicit `application` container |
| `shadi.values.yaml` | SHADi only: the server Secret name |
| `operator.values.yaml` | Optional local operator overlay: local image, explicit scope and external prerequisites |
| `envoy.yaml`, `sidecar-spec.yaml` | Plaintext bootstrap and routes from the CF stack, retargeted at the application container. Replace the example identities with a registered MAS |

Order of precedence: `values.yaml`, adapter values, resolved image settings, generated SHADi/CF values,
then `KUBERNETES_VALUES`. Build/load read the images from the same rendered Helm configuration.
The sample application writes its Nginx configuration under `/tmp` and listens on port 8080.
It answers `/tools` (and other paths) with HTTP 200 and the received `traceparent` followed by a newline.

## Secrets

`make minikube-secrets` (also part of `run`) writes a throwaway CA and certificates to
`deployments/local/minikube/.certs/` (gitignored) and creates, only when absent: the journal server and
client Secrets, the database password, and for SHADi the server Secret. For SHADi it also issues one client
certificate per `spiffe://` URI in the host registry (`sender.crt`, `receiver.crt` by default) so you can
call the verifier through `make minikube-forward`. The SHADi registry defaults to the chart's
`examples/shadi-hosts.json`, which shows structure only: set `KUBERNETES_SHADI_CONFIG` to a registry with
your MAS, DIDs and SLIM names.
New development CAs include critical CA constraints and certificate-signing key usage for strict
X.509 clients. Existing certificates and Secrets are reused unchanged; use a fresh certificate
directory and namespace for a separate test CA instead of replacing an existing trust chain.

For a planned journal leaf rotation, provision versioned Secrets externally and
select them with `journal.serverSecret` / `journal.clientSecret` in
`KUBERNETES_VALUES`, then upgrade. The `secrets` helper deliberately does not
overwrite existing Secrets and is not a rotation controller. Follow the
[shared rotation/restart procedure](../../helm/ioc-enforcement-proxy/README.md#journal-credential-rotation-and-restart),
including drain, acknowledged IDs and loss metrics. The
[2026-10-29 secure-journal qualification](../../../demos/mini-kube/noa/docs/validation.md)
records the actual shared chart and real NOA results separately.

## Checking an allow

With CF and Demo CE up, configure an identity allow rule for your MAS/source/destination,
or supply the evidence required by its content rules. Point the route at those identities
and call it through Envoy:

```sh
make minikube-forward &                      # Envoy on 127.0.0.1:9010, BFF on 9005
curl -i -X POST http://127.0.0.1:9010/tools -d '{"q":"x"}'
curl -s http://127.0.0.1:9005/v1/audit-records   # appliedOutcome ALLOWED, upstreamInvocation COMPLETED
```

An allow reaches the application container, which answers HTTP 200 with the received
`traceparent` and a newline. With CF down the same request returns 403 `blocked: enforcement unavailable` and the audit
record shows `posture=fail_closed`.

## What this does not verify

It does not exercise CF or the journal end to end: the Deployments' probes only check listeners. Send a
request for a registered MAS and read the audit record in the UI to confirm a real allow.
