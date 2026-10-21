# Local Minikube

Runs the chart in Minikube against the CF stack from `ioc-scale-cf-deployment`, with the same defaults
and host ports as that stack's `enforcement/` flavors. Development only: plaintext CF, throwaway
certificates, locally built images. Never use these files for a release.

## Prerequisites

- That repository's stack running on this host (`make up` there). Minikube reaches it through the host
  address (the published `cfn-svc` gRPC port 9003, plaintext). Pods do not always resolve
  `host.minikube.internal` (the cluster DNS can lack the record), so the script resolves the host's
  address on the node and passes it as `proxy.cfAddress` before your `KUBERNETES_VALUES`. Set
  `KUBERNETES_CF_ADDRESS=host:port` to choose it yourself.
- For an allow, CF needs a registered MAS and a CE that knows it, and the route in `sidecar-spec.yaml`
  must use that MAS and agents. The policy CE reads each trace's findings from OXP, so `oxp-api` must be
  up (`docker compose up -d oxp-api` in that repository); without it CF answers `Unavailable` and the proxy
  fails closed with `cf_error`. An unknown MAS is denied.
- A running Minikube profile, Docker, Helm, `openssl`, and `GITHUB_TOKEN` for the private CF Go module
  (used only by `docker build`).

## Run

```sh
make minikube-run                      # build, load, secrets, install, wait, then forward (Envoy)
make minikube-run adapter=shadi        # SHADi verifier instead
make minikube-forward                  # only the forwards, e.g. in a second terminal: UI 9004, BFF 9005, Envoy 9010/9011/9012 or SHADi 9013
make minikube-status
make minikube-down                     # add KUBERNETES_PURGE=true to remove PVC, Secrets, namespace
```

`MINIKUBE_PROFILE`, `KUBERNETES_NAMESPACE`, `KUBERNETES_RELEASE`, `KUBERNETES_VALUES` (optional, applied
last), `ENFORCEMENT_PLATFORM` (build architecture, default this host's, as in the CF stack) and the host
port variables are the same names the CF stack uses. See `scripts/deploy/minikube-enforcement-proxy.sh help`.

## Files

| File | Role |
|---|---|
| `values.yaml` | Common overrides: local image names and tags (the one place the script reads them from), `fullnameOverride`, CF address, capture size and redaction defaults, UI on |
| `envoy.values.yaml` | Envoy only: an unprivileged nginx echo as the explicit `application` container |
| `shadi.values.yaml` | SHADi only: the server Secret name |
| `envoy.yaml`, `sidecar-spec.yaml` | Plaintext bootstrap and routes from the CF stack, retargeted at the application container. Replace the example identities with a registered MAS |

Order of precedence: `values.yaml`, adapter values, SHADi host registry, then `KUBERNETES_VALUES`.

## Secrets

`make minikube-secrets` (also part of `run`) writes a throwaway CA and certificates to
`deployments/local/minikube/.certs/` (gitignored) and creates, only when absent: the journal server and
client Secrets, the database password, and for SHADi the server Secret. For SHADi it also issues one client
certificate per `spiffe://` URI in the host registry (`sender.crt`, `receiver.crt` by default) so you can
call the verifier through `make minikube-forward`. The SHADi registry defaults to the chart's
`examples/shadi-hosts.json`, which shows structure only: set `KUBERNETES_SHADI_CONFIG` to a registry with
your MAS, DIDs and SLIM names.

## Checking an allow

With the CF stack, a policy CE and `oxp-api` up, point the route at your MAS and call it through Envoy:

```sh
make minikube-forward &                      # Envoy on 127.0.0.1:9010, BFF on 9005
curl -i -X POST http://127.0.0.1:9010/tools -d '{"q":"x"}'
curl -s http://127.0.0.1:9005/v1/audit-records   # appliedOutcome ALLOWED, upstreamInvocation COMPLETED
```

An allow reaches the application container (nginx answers 404 for `/tools`, which proves the upstream
was called). With CF down the same request returns 403 `blocked: enforcement unavailable` and the audit
record shows `posture=fail_closed`.

## What this does not verify

It does not exercise CF or the journal end to end: the Deployments' probes only check listeners. Send a
request for a registered MAS and read the audit record in the UI to confirm a real allow.
