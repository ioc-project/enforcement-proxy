# NOA Kubernetes parity implementation plan

User-authorized scope: make the Kubernetes setup match the existing Compose demo for both Envoy and SHADi. No commit or push. Keep the isolated worktree and the active Kubernetes context; preserve unrelated Compose processes and database data.

1. Audit Compose startup, image/environment precedence, registered MAS identities, manual onboarding, traffic routes, platform closure, verification, CI and docs. Track execution in Beads `ioc-scaling-enforcement-proxy-q8vq`.
2. Align shared environment loading and image pins; expose the same public lifecycle through `make demo` with either infra and adapter. Retain Kubernetes-specific storage/network endpoints explicitly.
3. Keep operator A2A adoption on Envoy; add Compose-equivalent mTLS MCP/LLM gateway using its source configuration and credentials helper. Verify all 16 route definitions.
4. Reuse native SHADi Python runtime, Rust hosts, credential generator and verifier for Kubernetes. Preserve its ingress/A2A scope and direct MCP/LLM behavior.
5. Add Management UI and OXP platform dependency closure with referenced Secrets. Implement bootstrap=no, register-ce and attach; retain a shared MAS identity across CE, proxies and hosts.
6. Add meaningful configuration/manifest/onboarding tests, render both Helm variants and run the complete Python suite. Deploy and qualify each adapter on the authorized local Minikube profile, retaining failed evidence and restoring CFN after outages.
7. Reconcile documentation/CI, safely export Beads and generate views. Report observed proof and any limitations separately.

Adapter and platform modules are implemented independently; the main worker owns shared lifecycle/configuration and integration. No synthetic CE evidence or enforcement bypass counts as native qualification.
