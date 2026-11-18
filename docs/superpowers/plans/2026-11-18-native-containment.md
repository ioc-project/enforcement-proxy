# Native containment Implementation Plan

> Execute inline using superpowers:executing-plans. No commits, pushes or existing-cluster mutations.

**Goal:** Block native adopted workloads before process start unless node-installed containment is proven.
**Architecture:** Chained CNI installs per-netns filters and signs exact-instance receipts; a mandatory init verifies them. Reuse the barrier for IPC-only SHADi.
**Tech Stack:** Go, Ed25519, iptables/ip6tables, Kubernetes, Helm, isolated Docker Linux fixtures.
**Spec:** ../specs/2026-11-18-native-containment-design.md

## Global Constraints
- Preserve existing worktree changes and canonical CFN identity/audit contracts.
- No business persistence; signed receipts are technical runtime state.
- Root/node administrator is trusted; applications have no capabilities, trusted UID or protected mounts.
- Never claim full native qualification from source tests or Docker probes.

## Review Focus
- Missing CNI or forged/stale receipt must prevent application execution.
- Loopback, Pod/node IP, proxy admin and IPv6 cannot provide direct exits.
- Untrusted containers cannot acquire transport UID or mount signing/runtime credentials.
- DNS and reply exceptions cannot authorize arbitrary new connections.
- Repeated ADD/CHECK, partial installation and replacement netns fail closed.

### Task 1: Kernel policy and authenticated instance receipts
- [x] Tests: rules admit only pinned transport/operational paths; reject unsafe input; receipt substitution and signature tampering fail.
- [x] Implement backend/internal/nodeguard policy, rules and receipts.
- [x] Run Go tests, including negative identity/namespace/netns/hash checks.

### Task 2: CNI and process-start barrier
- [x] Tests: install failures cannot publish receipts; CHECK verifies actual rules; absent proof blocks wait.
- [x] Implement backend/cmd/ioc-node-guard with CNI ADD/CHECK/DEL and wait subcommand.
- [x] Package explicit node installation, config/key handling and namespace-scoped RBAC.

### Task 3: Native operator integration and SHADi boundary
- [x] Tests: generated startup init and expected proof are mandatory; legacy cooperation cannot claim containment.
- [x] Wire required guard configuration, template ownership, public key and instance receipt admission.
- [x] Restrict SHADi contained applications to IPC; reject direct-provider coverage claims.

### Task 4: Qualification and evidence
- [x] Run isolated kernel negative probes with receiver counters and positive mediated paths.
- [x] Run affected Go suites, build, manifests, docs checks and inspect final diff.
- [ ] Record exact live scope and update Beads; only close acceptance proved by executed checks.

Validation: full build/backend suite, CLI65, Rust hosts, isolated Linux kernel/CNI/receipt/gate and IPC group checks passed. Kubernetes campaign remains in progress; jcry stays open.
