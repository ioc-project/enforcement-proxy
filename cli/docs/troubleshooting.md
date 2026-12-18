# Troubleshooting

## Python gateway checks

Follow the [Python quickstart](guide/python-quickstart.md) to inspect each
workload and destination. A failed `doctor --live` check exits 2. If a TCP
check fails, check DNS and ports from the gateway network. If the identity
check fails, verify the declared keys and CF IDs before changing policy.

## Start with local checks

Use the same file as `up`. The v2 examples use `ioc.yaml`. For a v1
installation, replace the filename with `setup.yaml`.

```sh
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli compatibility -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
```

`doctor` checks tools, input files and bundled resource integrity. `plan` previews
operations without deploying services. These checks do not establish live service
connectivity, image compatibility or enforcement. Inspect `doctor`’s `ready` field
and failed checks; an unready diagnostic still exits 0 with `ok: true` in JSON mode.

`compatibility` resolves Compose inputs locally or reads rendered Kubernetes
manifests passed with `--input-file` or `proxy.application_files`. It does not
start services or read cluster Secrets. Status `blocked` exits 2 with the report
in JSON `data`; fix its named checks before retrying. `needs-verification` keeps
TLS, activity metadata, pre-decision evidence and live qualification explicit.
New installations and demo enrollment repeat the check before proxy changes.

If enrollment reports `incompatible_application`, run `compatibility` against
the same setup file. Check exact workload references, provider mappings, supported
HTTP connections, effective probes and adapter-specific runtime settings. Do not
remove state or register another MAS to bypass a compatibility error.

## Inspection commands reject `--dry-run`

Inspection commands do not support previews and reject this flag as an argument
error. Use `plan --action ACTION` or lifecycle `--dry-run` for the
[supported plan actions](reference/cli.md#plan).

## The assistant does not appear

Prompts require a terminal on stdin and stdout. With redirected output, `--json`
or `--non-interactive`, supply choices such as `--adapter` and `--infra` explicitly.
Use `NO_COLOR=1` or `--no-color` to disable colors.

## Configuration already exists

`init` preserves an existing configuration and its inputs. Inspect that YAML to
continue, or select a different `--config` path for another installation. Set
native Compose projects, namespaces and release names deliberately; a new YAML
filename alone does not isolate resources.

## Input files or images are missing

Supply the actual MAS Compose files or existing Kubernetes workloads, identity or
registration file, runtime environment and qualified images. Setup needs no
external source checkout. For the Compose proxy runtime, `--images pull` uses
published images and `--images local` expects images already built/acquired. These
flags do not control Kubernetes pull policies or managed platform/CE images. Build
custom images in their owning project.
Check registry credentials and cluster image-pull access separately.

## Registration was interrupted

Retain the creation receipt and canonical identities. If the management service
created the MAS but its response was lost, run
`ioc-proxy-cli register --recover-mas-id EXACT_OWNED_MAS_ID`. Deleting private state
and repeating registration can create another MAS.

[Read the identity and recovery guide](guide/identities.md).

## Activation does not complete

Check scope, image compatibility, CF trust and component health. Kubernetes
activation requires current workload bindings, the intended identity revision and
valid runtime grants. A running Pod alone is insufficient.

For Compose, check that each selected application supplies an enabled, meaningful
healthcheck and the supported Linux/POSIX tools and private PID namespace. Missing
or disabled application healthchecks are rejected. OpenShell also rejects
unsupported native Compose features such as custom application mounts and shared
network/PID namespaces; review the supplied deployment inputs.

Envoy needs its qualified release bundle and mesh prerequisites. OpenShell needs compatible
containerd/Strict support, installed Agent Sandbox, demonstrated CNI isolation and
digest-qualified client/middleware images. Its evidence flags are assertions about
prerequisites you established, not installation switches.

Keep private state intact. See [infrastructure requirements](guide/infrastructure.md)
and [inspection commands](guide/lifecycle.md).

## Managed Compose v2

If `plan` requests an external CF address, check the selected file and
`platform.mode`. Omitting `platform` selects external CF. If both files
exist, the CLI defaults to `setup.yaml`. Use `-f ioc.yaml` explicitly.

A managed stack needs the local platform ports and a separate Compose
project. Stop the previous managed stack with its own `down` and
`platform-stop` commands before starting another. Preserve the original
`.ioc-proxy-cli/<name>/platform.env` and registration receipt with the
Docker volumes. If credentials are missing, restore the original state.
See the [demo lifecycle](guide/lifecycle.md#start-a-demo-with-the-cli).

## Platform is running but the MAS is not registered

`platform-up` manages CF/SCOPE only. Use `register` for registration, `ce-up` and
`associate-ce` for the optional CE, or `up` for the configured setup lifecycle.
`platform-stop` stops platform workloads while retaining persistent data.

## Installing the CLI and building docs

Install [ioc-proxy-cli from PyPI](https://pypi.org/project/ioc-proxy-cli/)
in a virtual environment with `python3 -m pip install ioc-proxy-cli`.
See the [installation guide](guide/installation.md) for the complete commands.

For development, install from the monorepo root using `make cli-install` or
`python3 -m pip install ./cli`. Build local docs with `make cli-docs` after installing
the docs extras described in the [development guide](guide/development.md).

## Compatibility still says needs-verification after a live campaign

This is the static analysis result, not a campaign-history lookup. Check the separate
`live_qualification` object or run `ioc-proxy-cli qualification status`. Locally
recorded evidence can match while static checks remain `needs-verification`.
A matching record with `result: failed` remains a failed campaign. Changed inputs
produce `stale`; missing or altered evidence cannot retain a matching status.
See the [qualification workflow](guide/mas-setup.md#track-live-qualification-separately)
for pre-campaign snapshots, explicit report association and scope/version limits.
