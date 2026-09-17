# scripts/

Implemented developer, documentation and runtime helpers.

| Helper | Purpose |
|---|---|
| `proto-generate.sh` | Generate proxy-owned audit stubs through the pinned Buf container |
| `run-enforcement-proxy-runtime.sh` | Start/render/stop the opt-in Envoy/audit Compose runtime with external CF |
| `envoy_composition_e2e.py` | Exercise an already provisioned runtime/CF fixture; no service provisioning |
| `generate_docs.py` | Reproduce Beads/ADR views; `--check` detects stale output |
| `check_docs_beads_consistency.py` | Export shape, generated views, local links/anchors and TOME headings |
| `install-beads-hooks.sh` | Check database/export agreement before installing the shared hook chain |
| `beads_github_sync.py` | Curated Beads-to-GitHub issue synchronization |
| `publish_docs_to_confluence.py` | Render/publish repository Markdown; use offline dry-run to preview |

## Envoy composition E2E

Set `ENVOY_COMPOSITION_E2E=1`, `ENVOY_E2E_JOURNAL_URL`, `ENVOY_E2E_ADMIN_URL` and
`ENVOY_E2E_INBOUND_ALLOW_URL`, `ENVOY_E2E_OUTBOUND_ALLOW_URL`, `ENVOY_E2E_BLOCK_URL`,
`ENVOY_E2E_CF_FAILURE_URL` for a prepared fixture. The current driver checks HTTP status,
traceparent injection counters and final audit outcomes. It does not independently count upstream
calls, test every shutdown/cancellation case or establish SLIM support. Those remain acceptance work.

## Documentation generation

```sh
bd export -o .beads/issues.jsonl
python3 scripts/generate_docs.py
make docs-beads-check
```

Only export after local Dolt/export reconciliation. Normal sync uses `bd dolt pull/push` under the
active authorization policy. Never overwrite an export containing records absent from local Dolt.
The generator reads the export, not the database, and makes no network calls or issue mutations.
Generated pages are snapshots; pending remote sync means other checkouts may still differ.

The repository does not currently ship the legacy Minikube helper collection. See the actual
[deployment guide](../deployments/README.md), not inferred legacy commands.
