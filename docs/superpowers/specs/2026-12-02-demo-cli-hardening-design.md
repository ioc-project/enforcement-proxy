<!-- Copyright (c) 2026 Cisco Systems, Inc. and its affiliates -->
<!-- SPDX-License-Identifier: Apache-2.0 -->

# Demo CLI migration and setup hardening

## Status and intent

Design approved by Rafael on 2026-12-02. Beads task
`ioc-scaling-enforcement-proxy-dzt3` records implementation and qualification status.
Base is origin/main at 2dcd1b02 in the dedicated
worktree. Cover NOA and Example MAS, Envoy/OpenShell, Docker/Minikube,
for all 8 combinations. Make setup, retries and conflict diagnosis predictable.
The screenshot reports existing subnet names/capabilities causing errors.
Identify the resource and reproduce the failure before selecting its fix.

## Approach

Use demo-owned declarative inputs and invoke the public ioc-scaling CLI.
Keep make demo as the compatible entry point. Route platform/CE lifecycle where
configured, registration, workspace binding, proxy enrollment, status and
retirement through the CLI. Application builds/deployment, adapter prerequisites
and scenario verification remain demo-owned.

Embedding demo-specific commands in the generic CLI couples package releases to
applications. Continuing direct native enrollment leaves demos bypassing the CLI
contract. Demo-owned inputs exercise the shipped package and preserve ownership.

## Integration and compatibility

The entry points are scripts/demos/demo.sh, the Example MAS Docker scripts/run.py,
and the NOA and Example MAS Minikube runtime/run.py and scripts/run.py. The CLI's
api.py, management.py and operations.py already implement lifecycle orchestration,
receipt-based registration and native Compose/Helm delegation. Follow
 docs/specs/adapter-setup.md for canonical identity and activation contracts.

Generate stable installation configurations scoped to demo and deployment.
Preserve build/images options, bootstrap=yes/no, existing identity attachment,
image overrides, managed/external platforms, CE callbacks and current adapter
transition rules. Each demo owns its registration and native application inputs.
A generic helper may handle CLI invocation and structured errors. Keep application
imports, assets and build contexts within their owning demo.

Use the installed CLI with a documented development installation workflow.
Missing packages fail before mutation. Exercise installed-wheel behavior.
Preserve agent, MCP and provider IDs, and routing-only ingress. Kubernetes keeps
prepare, enroll, admitted-grant verification and activation ordering. OpenShell
retains authenticated gateways, sandbox checks, Agent Sandbox and CNI qualification.
Any reusable capability missing from the CLI is implemented there with tests.

Require ownership evidence before migrating legacy demo state. Retain canonical
identity artifacts and persistent data. Explain incompatible receipts and supply
scoped migration steps. Repeated execution resumes its recorded operation.

## Hardening

Trace public setup through CLI, management API and native tools. Fix reproduced
failures and cover these cases with targeted regressions.

- Existing names and incompatible resources, occupied ports, overlapping Docker
  networks and exhausted address pools. Identify scope/resource in diagnostics.
- Partial failures and lost creation responses. Preserve operation identity,
  bound retries/waits and recover through ownership receipts.
- Repeated/concurrent setup, stable configuration and locking. Detect conflicting
  installations before mutation.
- Docker engine/Kubernetes context selection, credentials, files, prerequisites
  and images. Preserve structured error codes and redact secrets.
- Readiness and retirement. Verify current admitted identities/generations and
  cleanup while retaining databases, volumes and unrelated resources.

Distinguish CF registration conflicts from Docker network conflicts using source
and reproductions. Required upstream CF API changes become concrete dependencies
with evidence. Sibling repository changes require a separate scope decision.

## Verification and completion

Run CLI package tests, public launcher matrix tests and meaningful regressions
for first setup, repeated up, attach, down/up, conflicting input and interrupted
registration. Run repository build/test/documentation consistency checks.

Live qualification uses isolated installation names/profiles and real CF/SCOPE/CE
inputs, sequentially where resources/ports are shared. Preserve explicit outage
opt-ins, protocol coverage and independent execution/audit checks. Record commands,
revision and results per matrix cell. Missing credentials, images or infrastructure
are explicit live blockers. Completion requires all 8 migrations and verification,
with remaining live blockers reported accurately.

Update demo guides, CLI integration guidance, portal quickstarts and architecture
to match delivered behavior. Implementation choices such as helper placement and
test factoring belong to the implementer within existing repository conventions.

## Tracking constraint

The original primary checkout has unrelated pending snapshot edits. Tracking uses
the supported synchronization workflow in an isolated primary clone at the same
main revision, preserving those edits. Task `ioc-scaling-enforcement-proxy-dzt3`
owns progress and qualification status; only its intentional exported updates are
copied into this worktree. Beads remains the source of task status.
