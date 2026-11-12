# Executable demos

- [Example MAS developer guide](docker-compose/example-mas/README.md): independent agents, MCP and real Observe SDK.
- [Docker Compose](docker-compose/README.md): native NOA Envoy and SHADi deployments.
- [Example MAS on Minikube](mini-kube/example-mas/README.md): native full stack with Envoy or SHADi.
- [Minikube](mini-kube/README.md): independent Kubernetes application and installation values.
- [NOA guide](docker-compose/noa/README.md): onboarding, canonical identities and verification.

## Single entry point

The third Docker profile is [NOA OpenShell](docker-compose/noa/openshell/README.md):
`make demo name=noa adapter=openshell infra=docker action=up|verify|down`.
It adds an authenticated v0.1.6 gateway while reusing NOA's existing external CF/OXP services.
OpenShell audit delivery uses the published CFN middleware variants; a native OpenShell run on a compatible Linux host
remains required to qualify this integration. There is no local audit fallback.
Its guide owns the profile's onboarding, ports and current qualification limits.

```sh
make demo name=noa adapter=envoy infra=docker action=doctor
make demo name=noa adapter=envoy infra=docker
make demo name=noa adapter=envoy infra=docker action=verify
make demo name=noa adapter=envoy infra=docker action=down
make demo-help
```

Use `adapter=shadi` or `infra=mini-kube` for the other profiles. Defaults are
`adapter=envoy`, `infra=docker`, `action=up`, `images=local` and `build=true`.
`build=false` reuses acquired images. Published image mode uses `images=pull`.

[ADR0044](../docs/decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md)
owns adapter setup: the controller combines native application connections with
complete canonical IDs and generates adapter configuration and credentials.
Docker uses the public runtime Compose recipe. Kubernetes uses native workload
and operator values. Each demo owns its application, onboarding, verification and
UI files; there are no cross-demo imports, build contexts or symlinks.
There is no legacy setup flow or runtime CFN identity resolution.

`bootstrap=yes` explicitly provisions CFN demo records and captures IDs once.
`bootstrap=no` starts the platform; adopt an existing MAS with
`action=attach identity=/absolute/identities.yaml`. The artifact supplies every
agent, MCP and provider identity plus MAS_ID and the fixed `default` workspace.
The runtime does not choose records by names or URLs.

`doctor` and `config` validate inputs without printing secrets; they are not live
enforcement qualification. `verify` retains native Observe/CE checks and compares
canonical MAS/member IDs in audit records. Envoy governs outbound A2A/MCP/LLM;
SHADi governs ingress/A2A and experimental native MCP `tools/call`, while LLM stays
direct. See each guide for dated evidence and explicit coverage limits.

`down` retires the selected installation and stops demo workloads while retaining
platform services, databases and volumes. Fixed CF ports are shared: manage
competing stacks explicitly. No cleanup command prunes unrelated Docker objects.
