# Actions

<!-- kind: dynamic · source of truth: GitHub (this file); action capture may also come from agents -->

Open and closed **actions** — a named person doing a specific thing by a specific date. Actions
are lighter than Beads issues: they capture commitments made in a conversation, especially ones
whose owner sits outside this T3. Anything that becomes engineering work graduates to a Beads
issue and is closed here with a pointer.

## Open

| # | Action | Owner | Raised | Due | Status | Context |
|---|---|---|---|---|---|---|
| A1 | Draft the Enforcing Cognition Fabric API contract — submitted-item and `Disposition` shapes, sync/async, fail-open vs fail-closed default | Jean | 2026-07-29 | 2026-09-11 | Open | The highest-leverage open item; four data paths implement it. [`issues.md`](issues.md) I1, `-2my` |
| A2 | Circulate [`charter.md`](charter.md) with Area leads and close out the `_(confirm)_` KPI targets | Jean | 2026-07-28 | 2026-08-14 | Open | `ioc-scaling-enforcement-proxy-j5d` |
| A3 | Confirm whether "OXB" is the same component as OXP, then normalize every document | Jean | 2026-07-28 | 2026-08-14 | Open | Bundled with A2. `-j5d` |
| A4 | Settle with CF and OXP whether the Cognition Store contract is CF's or OXP's | Jean | 2026-07-29 | 2026-09-30 | Open | Changes who [`dependencies.md`](dependencies.md) P3 is with. `-ezb` |
| A5 | Confirm the first Enforcing-tier consumer for the December prototype — CASA or Detective Investigations | Jean | 2026-07-29 | 2026-09-30 | Open | Determines whether dependency P4 or P5 is on the critical path. `-pon` |
| A6 | Choose the validation environment and the demo scenario — Mycelium playground vs MAS-Lab | Rafa | 2026-07-29 | 2026-09-30 | Open | Every charter KPI is measured "in the reference MAS", and there isn't one. `-40p`, `-are` |
| A7 | Decide the shared mediation abstraction between the Envoy-filter and Cilium data paths, before the Cilium spike | Corentin | 2026-07-29 | 2026-10-30 | Open | Cheapest to draw before either exists. [`discussions.md`](discussions.md) #8, `issues.md` I5 |
| A8 | Scope bypass prevention explicitly, or state the coverage boundary in every deliverable | Corentin | 2026-07-29 | 2026-10-30 | Open | Currently out of charter scope while other teams build on our coverage. `-4fo` |
| A9 | Install the Beads git hooks into `.git/hooks/` so the JSONL export is not manual | Rafa | 2026-07-29 | 2026-08-21 | Open | TOME reads only `.beads/issues.jsonl`; a stale export means a stale wiki. `issues.md` I12 |
| A10 | Resolve disagreement D2 — may the proxy ever decide locally, or only apply? | Jean | 2026-07-29 | 2026-09-11 | Open | Bears on the latency risk. Resolve with A1. `issues.md` D2 |
| A11 | Dry-run the Beads → GitHub Issues workflow, then enable it by setting repo variable `BEADS_GITHUB_SYNC_ENABLED=true` | Rafa | 2026-07-29 | 2026-08-14 | Open | The workflow ships **inert** — every run is a dry run until the variable is set, because a live first run opens ~40 issues in a shared org repo. Run it manually from the Actions tab with `dry_run: true`, read the log, then flip the variable. `issues.md` I13, `-5uh` |

## Closed

| # | Action | Owner | Closed | Outcome |
|---|---|---|---|---|
| C1 | Realign every project document to the GATS instantiation architecture | Jean | 2026-07-29 | Done — charter, architecture, specs, ADRs, roadmap, and `.tome/wiki.md` rewritten. `ioc-scaling-enforcement-proxy-4cp` |
| C2 | Add the 8 missing `docs/` templates required by the org template spec | Jean | 2026-07-29 | Done — all 10 present. `-4cp.2` |
| C3 | Make the roadmap retrievable by an agent with GitHub-only tools | Jean | 2026-07-29 | Done — `.tome/wiki.md` now derives the roadmap from `.beads/issues.jsonl` instead of the unavailable `bd` CLI. `-4cp.6` |
| C4 | Give the Cilium flavor and the interceptor SDK first-class roadmap standing | Jean | 2026-07-29 | Done — dedicated epics created; the SDK epic supersedes hackathon epic `-j3c` and discussion `-fse`. `-4cp.7` |
| C5 | Fix the broken `docs/hackathon.md` reference cited by two Beads epics | Jean | 2026-07-29 | Done — [`hackathon.md`](hackathon.md) added. `-4cp.8` |

## Conventions

- Every action has **one named owner** and **one due date**. An action without both is a wish.
- Status is one of `Open` · `In progress` · `Blocked` · `Done`.
- When an action becomes engineering work, file it in Beads and close the row here with the Beads
  ID as the outcome — do not track the same work in both places.
- Actions on people outside this T3 are legitimate and expected; that is largely what this file is
  for. Mirror them in [`status.md`](status.md) under *Asks*.
- Move rows to **Closed** rather than deleting them.
