# Status

<!-- kind: source · source of truth: GitHub (this file); refreshed weekly -->

Curated weekly status for async updates. **Newest period first.** Keep each period to the five
`###` sections below and a few lines each — this is a report card, not a changelog. The
authoritative issue state is always `bd`.

---

## Week of 2026-07-27

**Period:** 2026-07-27 → 2026-08-02 · **Health:** 🟡 At risk · **Next milestone:** Enforcing CF
API contract specified (Sep 2026)

### Headline

The project's documentation has been realigned to the GATS instantiation architecture. The proxy
is now correctly described as mediating all L9 conversations and tool calling and applying a
`Disposition` (block / modify / inject) obtained through the Enforcing Cognition Fabric APIs —
replacing the previous, narrower "Envoy is the sole allow/block point" framing. Still
pre-implementation: no source code exists.

### Shipped

- [`charter.md`](charter.md) rewritten as a pitch-oriented charter against the merged org
  template, leading with the argument that the Enforcing tier cannot exist without this proxy.
- All 10 required `docs/` templates now present, including new
  [`architecture.md`](architecture.md), [`dependencies.md`](dependencies.md),
  [`issues.md`](issues.md), and [`decision-log.md`](decision-log.md).
- ADRs 0001 and 0002 rewritten in place; 0007 (deployment flavors) and 0008 (white-box /
  black-box operating models) added.
- [`../.tome/wiki.md`](../.tome/wiki.md) rewritten so the TOME ingest agent can rebuild the whole
  wiki — including the roadmap — from GitHub alone.
- Roadmap re-sequenced in Beads toward a working prototype and demo on **2026-12-04**, with
  dedicated epics for the **Cilium flavor** and the **interceptor SDK data path**.

### On track

- Kubernetes-first delivery shape: sidecar + Envoy filter as the default flavor, with eBPF trace
  propagation.
- The white-box / black-box split is settled and documented, so adoption no longer assumes the
  team owns the MAS.

### At risk / slipped

- **The Enforcing CF API contract is still unspecified** (`ioc-scaling-enforcement-proxy-2my`). It is
  implemented four times over — sidecar+Envoy, eBPF, Cilium, SDK — so this is the highest-leverage
  open item on the roadmap and the reason health is amber rather than green.
- **No agreed reference MAS or demo venue** (`ioc-scaling-enforcement-proxy-are`). Every charter KPI is measured "in the reference
  MAS"; there isn't one yet.
- **Charter KPI targets unconfirmed** (`ioc-scaling-enforcement-proxy-j5d`) — notably the added-latency budget, which bounds the
  design.

### Asks

- Area leads: confirm the KPI target values (`ioc-scaling-enforcement-proxy-j5d`).
- CF and OXP T3s: review the Enforcing CF API contract once drafted, and settle whether the
  Cognition Store contract is theirs or OXP's (`ioc-scaling-enforcement-proxy-ezb`).
- CASA / Detective Investigations: confirm which team is the first Enforcing-tier consumer for the
  December prototype (`ioc-scaling-enforcement-proxy-pon`).

---

## Template for a new period

Copy this block to the top, above the most recent period.

```markdown
## Week of YYYY-MM-DD

**Period:** YYYY-MM-DD → YYYY-MM-DD · **Health:** 🟢 On track | 🟡 At risk | 🔴 Blocked · **Next milestone:** <name> (<date>)

### Headline
_One or two sentences: the single most important thing a reader should take away._

### Shipped
_What completed this period. Link the Beads ID or the file._

### On track
_What is progressing as planned. Brief._

### At risk / slipped
_What moved, why, and the new date. Link the issue in `issues.md`._

### Asks
_What this team needs from someone else, named._
```

## Conventions

- **Health** is one of 🟢 On track · 🟡 At risk · 🔴 Blocked, and must be justified by a row in
  *At risk / slipped* whenever it is not green.
- Reference issues by Beads ID (`ioc-scaling-enforcement-proxy-xxx`) so the status is traceable.
- Risks belong in [`issues.md`](issues.md); this page reports on them, it does not replace them.
- Progress against the roadmap belongs in [`roadmap.md`](roadmap.md)'s *Progress Summary*; this
  page is the weekly cadence, that page is the roadmap-level view.
- Retain past periods. Trim to the last ~8 weeks and archive older ones if the file gets long.
