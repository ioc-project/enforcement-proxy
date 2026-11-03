# Executable demos

- [Docker Compose](docker-compose/README.md): the current runnable demo profiles.
- [Minikube](mini-kube/README.md): NOA with Compose-aligned Envoy and SHADi lifecycle, configuration and enforcement paths.
- [NOA MAS](docker-compose/noa/README.md): bootstrap script, Envoy setup, SHADi credential generator and verification helpers (the CE is the published `demo-ce`).

Adapter and transport choices remain within each demo profile rather than defining the
top-level directory layout.

## Single entry point

The third Docker profile is [NOA OpenShell](docker-compose/noa/openshell/README.md):
`make demo name=noa adapter=openshell infra=docker action=up|verify|down`.
It generates an isolated authenticated v0.1.6 gateway and real CF/OXP deployment from existing
demo inputs. The UI defaults to `18190`. Coordinate live startup/outage verification first;
the current reference Financial/OpenShell stack and unrelated CF containers are not its targets.

Run from the repository root:

```sh
make demo name=noa adapter=envoy action=doctor
make demo name=noa adapter=envoy build=false
make demo name=noa adapter=envoy action=logs
make demo name=noa adapter=envoy action=status
make demo name=noa adapter=envoy action=down
make demo-help
```

`bootstrap=yes` (default) runs `demos/docker-compose/noa/bootstrap/bootstrap.py` on the host to bind the workspace, create the MAS,
register its agents and associate the CE. For a live walkthrough that onboards the MAS in the CFN UI use `bootstrap=no`, then
`action=register-ce` and `action=attach mas_id=<uuid>`; see
[Onboarding from the CFN UI](docker-compose/noa/README.md#onboarding-from-the-cfn-ui-bootstrapno).
`up` also starts the CFN UI (http://localhost:9001) and the OXP workers of the CF deployment.

`name` is required. Defaults are `adapter=shadi` (NOA uses `envoy`), `infra=docker`, `action=up`
and `build=true`. The only demo name is `noa`. Keep the same adapter
and environment for subsequent commands. Old per-demo Make targets have been
removed; use this dispatcher for all lifecycle actions. `ADAPTER` remains an
accepted environment default, overridden by an explicit lowercase `adapter`.

For the NOA MAS, `up` builds the selected adapter and required
shared images, starts real CF/OXP plus the demo CE, audit database/mediation-core and
Explorer, then waits for the selected Compose services before printing URLs.
`build=false` skips local builds; prepare the images first. It does not bypass
configuration or readiness checks. `DEMO_WAIT_TIMEOUT` sets the final Compose
readiness timeout in seconds (default 180).

`doctor` checks configuration, Docker/Compose and Python availability without
starting services or printing interpolated configuration. It does not prove
private-registry access, valid LLM credentials, Landlock containment or enforcement.
`config` validates the Compose configuration without printing environments, then lists services.
`logs` follows the selected stack with the last 100 lines per service;
application logs may contain sensitive demo content.

`down` removes the selected NOA workload/adapter path while preserving shared services and volumes.
The demos share fixed CF names/ports: stop a competing demo explicitly before
starting another. Switching adapters within a demo preserves data. Neither
`doctor` nor startup success replaces `action=verify` for allow/block evidence.

`infra=mini-kube adapter=envoy|shadi` selects the [NOA Minikube demo](mini-kube/noa/README.md). It shares Compose configuration, manual onboarding and adapter scopes. Envoy combines operator A2A adoption with the MCP/LLM gateway; SHADi uses trusted sender hosts. The single
[NOA MAS](docker-compose/noa/README.md) boots its shared stack directly with either
adapter; the retired `noa-trip-planner` and `noa-a2a` selectors are rejected.
Its application is the image published from `oxp-sample-apps/noa-trip-planner-a2a`, not the other NOA samples.
Envoy mediates calls emitted by the MAS; UI-to-MAS is direct. The latest 16-route qualification and rename/deployment status
are recorded in the [NOA qualification guide](docker-compose/noa/README.md).
OXP and CFN run from published images; only the enforcement components are built
locally from this checkout, the SHADi host (`ioc-shadi-host`) and verifier included. The images
CI publishes (`ioc-scaling-enforcement-proxy-*`) are for stacks outside this repository, such as
`ioc-scale-cf-deployment`. The demo itself runs on a sibling checkout of that repository, and
`make demo` checks the [contract](docker-compose/noa/README.md#contract-with-the-cf-stack) it assumes from it.
See the [NOA demo](docker-compose/noa/README.md).
