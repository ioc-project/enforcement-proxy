# Executable demos

- [Docker Compose](docker-compose/README.md): the current runnable demo profiles.
- [Kubernetes](k8s/README.md): reserved for future Kubernetes demos; not implemented yet.
- [Shared fixtures](shared/README.md): Fake CE, bootstrap, OTel publication and OXP client.

Execution modes share the fixtures in `shared/`. Adapter and transport choices remain
within each demo profile rather than defining the top-level directory layout.

## Single entry point

Run from the repository root:

```sh
make demo name=financial-assistant adapter=shadi infra=docker
make demo name=financial-assistant adapter=shadi action=verify
make demo name=sre adapter=envoy action=doctor
make demo name=sre adapter=envoy build=false
make demo name=sre adapter=envoy action=logs
make demo name=sre adapter=envoy action=status
make demo name=sre adapter=envoy action=down
make demo-help
```

`name` is required. Defaults are `adapter=shadi` (NOA uses `envoy`), `infra=docker`, `action=up`
and `build=true`. Names are `sre`, `financial-assistant` and `noa`;
`financial` is an accepted alias. Keep the same adapter
and environment for subsequent commands. Old per-demo Make targets have been
removed; use this dispatcher for all lifecycle actions. `ADAPTER` remains an
accepted environment default, overridden by an explicit lowercase `adapter`.

For Financial, SRE and NOA MAS, `up` builds the selected adapter and required
shared images, starts real CF/OXP plus the demo CE, audit database/mediation-core and
Explorer, then waits for the selected Compose services before printing URLs.
`build=false` skips local builds; prepare the images first. It does not bypass
configuration or readiness checks. `DEMO_WAIT_TIMEOUT` sets the final Compose
readiness timeout in seconds (default 180).

`doctor` checks configuration, Docker/Compose and Python availability without
starting services or printing interpolated configuration. It does not prove
private-registry access, valid LLM credentials, Landlock containment or enforcement.
`config` prints full Compose configuration for Financial/SRE and may expose secrets.
For NOA it validates without printing environments, then lists services.
`logs` follows the selected stack with the last 100 lines per service;
application logs may contain sensitive demo content.

`down` removes the selected NOA workload/adapter path while preserving shared services;
Financial/SRE also stop their shared Compose stack. All retain volumes.
The demos share fixed CF names/ports: stop a competing demo explicitly before
starting another. Switching adapters within a demo preserves data. Neither
`doctor` nor startup success replaces `action=verify` for allow/block evidence.

`infra=k8s` fails explicitly: Kubernetes demos are not implemented yet. The single
[NOA MAS](docker-compose/noa/README.md) boots its shared stack directly with either
adapter; the retired `noa-trip-planner` and `noa-a2a` selectors are rejected.
Its source is `oxp-sample-apps/noa-trip-planner-a2a`, not the other NOA samples.
Envoy mediates calls emitted by the MAS; UI-to-MAS is direct. Content evaluation
remains pending. The latest 16-route qualification and rename/deployment status
are recorded in the [NOA qualification guide](docker-compose/noa/README.md#qualification-and-limits).
OXP builds default to local source with build-only credentials in the CF deployment's
ignored `.env.build`; see [shared setup](shared/README.md).
