# Spec — Traffic Paths

The initial release protects **four** in-scope MAS traffic paths. "All communication" means
all configured, in-scope application traffic — a workload that can bypass the proxy is not
enforced.

| # | Path | Description |
|---|------|-------------|
| 1 | client → agent | A caller reaching an agent. |
| 2 | agent → external LLM | An agent calling an external model provider. |
| 3 | agent → agent (A2A) | Agent-to-agent communication. |
| 4 | agent → MCP server | An agent calling an MCP server/tool. |

## Interception modes

- **Delegation (explicit)** — traffic is routed through the proxy on purpose.
- **Transparent** — the proxy is placed beside the workload and captures traffic without the
  caller targeting it explicitly.

## Boundaries / needs design

TLS interception, HTTP `CONNECT`, non-HTTP protocols, and bypass prevention are **not** yet
covered and require explicit design before they can be claimed. See the
[charter](../charter.md) non-goals.
