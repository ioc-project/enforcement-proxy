# 0006 — Initial project structure mirrors the legacy layout as a README-first skeleton

**Status:** Accepted

## Context

This repository is the successor to the legacy `ioc-proxy` project and starts greenfield. We
need a structure an ingesting agent (TOME, via `.tome/wiki.md`) and humans can navigate before
any implementation exists, without committing to detailed architecture prematurely.

## Decision

Adopt an initial structure that **mirrors the legacy `ioc-proxy` component layout**, materialized
as a **README-first skeleton** (folders + a high-level README each, no source or build manifests
yet):

- **Components:** `backend/` (with `api/`, `cmd/`, `internal/`, `pkg/`, `bpf/`), `frontend/`,
  `wasm/`, `sdk/`, `deployments/`, `scripts/`.
- **Docs:** `docs/` holds `charter.md`, `team.md`, `roadmap.md`, `specs/`, and `decisions/`
  (these ADRs, plus `open-questions.md`).
  _Since superseded by the org's 10-template `docs/` set: `team.md` became
  [`team-assignments.md`](../team-assignments.md) and `open-questions.md` became
  [`discussions.md`](../discussions.md). Current index: [`docs/README.md`](../README.md)._
- **Roadmap & tasks:** tracked in **Beads** (Dolt-backed); `docs/roadmap.md` is the
  human-readable narrative. Task tracking uses `bd`, not TodoWrite or Markdown TODOs.
- **Agent guide:** `.tome/wiki.md` is the navigation entry point (repository map, project
  documents, how to read the roadmap, the enforcement flow).

Structure stays high-level until implementation begins; the first implementation step is tracked
as `ioc-scaling-enforcement-proxy-qmp.1` (bootstrap the backend module + Envoy L7 filter
skeleton).

## Consequences

- The repo is navigable and TOME-ingestible from day one; new contributors/agents start at
  `.tome/wiki.md` → `README.md` → `docs/README.md` → `bd ready`.
- Component roles are documented before code exists, reducing rework when implementation lands.
- Adding a real component means filling in its existing skeleton folder, not inventing layout.
- The layout intentionally tracks the legacy project, easing carry-over of proven structure
  (read-only `bpf/`, generated `api/server` and `sdk/`, three Go modules, etc.).
