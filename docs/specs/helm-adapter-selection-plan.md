# Historical Helm adapter selection plan

This page records the 2026-10-09 implementation campaign, not current installation instructions.
[ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md) removed its shared
audit/UI resources; [ADR 0051](../decisions/0051-retire-shadi-flavor-for-oss.md) retires its
SHADi selection and setup paths. Current behavior is in [Helm adapter selection](helm-adapter-selection.md).

The [original plan and execution evidence](https://github.com/ioc-project/enforcement-proxy/blob/caec868f/docs/specs/helm-adapter-selection-plan.md)
remain pinned for provenance. That historical campaign reported local render, build, unit,
Wasm and controlled integration checks; it did not establish live production CF/CE
qualification. No commands or resource examples from that plan are supported by this checkout.
