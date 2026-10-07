# Spec — retired native MCP/SLIM relay

## Status

On 2026-10-07 the user explicitly retired the old Go relay completely, including
its native MCP implementation, tests, container builders and interoperability
runner. There is no executable native MCP/SLIM enforcement adapter in this repo.
The earlier implementation/evidence is retained in Git history and dated ADRs;
it must not be presented as current runtime coverage.

This removal does not remove the Financial demo's real MCP service or SHADi
transport. See [Financial](../../demos/docker-compose/financial-assistant/README.md) and
[hosted validation](../../demos/shared/VALIDATION.md).

## Upstream basis

The retired relay used Go SLIM 1.4 bindings and a tools-only Python interoperability
fixture. Those dependencies and fixtures are no longer supported or built here.

## Supported profile

None for native MCP/SLIM relay enforcement. The previous
`AGENTBRIDGE_PROTOCOL=mcp` profile and native interoperability commands are retired.

## Enforcement and evidence

Historical native tool-call mediation is not current evidence. Hosted SHADi
sender/receiver records prove authorization, not remote tool execution.
Financial's functional MCP/LLM calls are not all mediated by the hosted boundary.

## Limits and identity

Retiring the old relay does not transfer its identity or MLS claims to SHADi.
Current hosted identity, activity binding and containment limits are documented
in the demo READMEs and ADR 0039.

## Verification and reproduction

The native relay tests and reproduction targets have been removed. Use the
current hosted/Envoy demo qualification commands. The accepted release scope
in ADR 0035 remains a separate commitment; deleting native MCP implementation
does not establish equivalent hosted MCP coverage.
