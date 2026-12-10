<!-- Copyright (c) 2026 Cisco Systems, Inc. and its affiliates -->
<!-- SPDX-License-Identifier: Apache-2.0 -->

# Demo CLI Hardening Implementation Plan

> Execute with superpowers:executing-plans in this worktree.

**Goal** Migrate all 8 demo combinations to ioc-scaling and verify resilient setup.

**Architecture** Demo-owned inputs feed the public CLI. Application deployment and
verification retain their native owners and physical activation sequence.

**Tech stack** Python, Bash, Docker Compose, Helm and Kubernetes.

**Spec** ../specs/2026-12-02-demo-cli-hardening-design.md (approved 2026-12-02).

## Constraints

Preserve canonical identities, startup fencing, data, installation ownership and
explicit outage opt-ins. Keep all changes local. Use the existing worktree at
2dcd1b02. Record task state in Beads. Use a separate disposable clone to run the
supported primary-checkout synchronization workflow while the original checkout
contains pending unrelated changes. Export only intentional task updates.

## Review focus

Lost registration replies, legacy state, concurrent setup, occupied networks/ports,
and adapter-specific readiness need explicit regression coverage in the tasks below.

## Task 1 — Public CLI integration contract

- [x] Inspect config, operations, registration and native state paths against each demo.
- [x] Add a generic invocation helper in scripts/lib/demo_cli.py that writes private,
  stable installation inputs and executes the installed CLI with structured errors.
- [x] Add Docker/Kubernetes CLI migration tests covering private inputs, missing CLI,
  scope drift, structured errors and all adapter/infra selections.
- [x] Run focused unittest discovery and the CLI suite.

## Task 2 — Docker demos

- [x] Migrate scripts/demos/demo.sh and demos/docker-compose/example-mas/scripts/run.py
  using the helper, with demo-owned registration and platform/CE inputs.
- [x] Preserve native build and gateway prerequisites and compatible existing state.
- [ ] Exercise first/repeated setup, attach and down/up for all six Docker cells.
- [x] Run Docker regressions and record six public config/doctor results plus live blockers.

## Task 3 — Kubernetes demos

- [x] Migrate demos/mini-kube/noa/runtime and demos/mini-kube/example-mas/scripts
  enrollment, registration and platform/CE lifecycle through CLI inputs.
- [x] Preserve prepare/enroll/grant/activate order and OpenShell prerequisites.
- [ ] Exercise all six Minikube cells, including identity replacement and retirement.
- [x] Run native configuration and lifecycle regressions; all six installed-CLI plans
  and bundled Helm renders pass. Live deployment remains separate.

## Task 4 — Setup hardening

- [x] Reproduce name/resource collisions and interrupted/concurrent setup through
  CLI entry points. Pin each observed failure with a regression before fixing it.
- [x] Improve diagnostics in cli/src/ioc_scaling/operations.py and management.py
  while retaining secret redaction and exact resource ownership.
- [x] Verify retries, ambiguous creation recovery and local preflight behavior.

## Task 5 — Integration and delivery

- [x] Update demo/CLI guides and portal quickstarts to match actual public flows.
- [x] Run make build, the backend-test/python-test constituents of make test,
  make docs-beads-check and CLI packaging checks.
- [x] Obtain a fresh whole-change review and address findings.
- [x] Export intentional Beads updates, regenerate views and inspect the full diff.
- [x] Report matrix evidence and concrete live blockers in the validation report.
