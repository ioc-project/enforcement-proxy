# Troubleshooting

## Start with local checks

```sh
ioc-scaling --config noa-setup.yaml doctor
ioc-scaling --config noa-setup.yaml plan
```

`doctor` checks tools, input files and bundled resource integrity. A successful offline check does not prove service connectivity or enforcement. `plan` previews the selected operations without deploying services.

## The assistant does not appear

Interactive prompts require a terminal on both stdin and stdout. With redirected output, `--json` or `--non-interactive`, supply `--adapter` and `--infra` explicitly. Use `NO_COLOR=1` or `--no-color` to disable color.

## Configuration already exists

`init` preserves an existing configuration and its inputs. Choose another `--config` filename for a new configuration, or inspect the existing YAML before continuing. For NOA, a different installation name does not create an isolated second stack.

## NOA application sources were not found

Pass `--source` pointing to a checkout containing the native Docker Compose and Minikube NOA recipes. The package supplies setup orchestration; the application checkout supplies application assets, policies and verification.

## Registration was interrupted

Keep the creation receipt and canonical identity artifacts. If the management service created a MAS but the response was lost, use the exact owned MAS ID with `--recover-mas-id`. Avoid deleting state and repeating registration: that may create a different MAS.

[Read the identity and recovery guide](guide/identities.md).

## Activation does not complete

Check the selected scope, image compatibility and component health. Kubernetes requires current workload bindings, the intended identity revision and valid runtime grants. A running Pod alone is not activation evidence.

Do not edit private state to bypass readiness or ownership checks. See [infrastructure requirements](guide/infrastructure.md) and [inspection commands](guide/lifecycle.md).

## Installing the CLI

Install from the monorepo root with `make cli-install` or
`python3 -m pip install ./cli`. This monorepo import does not publish packages
or documentation automatically. See [installation](guide/installation.md).
