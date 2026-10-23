# Spec - MCP mediation and retired relay

[ADR 0041](../decisions/0041-shadi-sender-verifier-replaces-slim-relay.md)
retired native MCP relay enforcement with the central AgentBridge relay.
The Go runtime, exclusive dependencies and interoperability fixtures were removed
on 2026-10-08 after the replacement A2A demos passed real CF/OXP qualification.
The current experimental sender implementation uses a separate transport and dependency.

## Supported profile

The [SHADi sender verifier](shadi-verifier.md#experimental-native-mcp-sender)
also accepts native MCP authorization requests from `crates/ioc-slim-mcp-host`.
The sender holds `tools/call` before SLIM publication, uses explicit source/tool/destination
bindings and sends only after CF allow. Initialization/discovery are ungoverned;
LLM stays direct in the NOA SHADi profile.

The native MCP host pins a temporary, unmerged `slim-mcp-rust` fork. This is an
experimental PoC dependency, with replacement tracked in
[issue #356](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/356); see the
[host dependency and release contract](../../crates/ioc-slim-mcp-host/README.md).
It does not require a SHADi fork or restore the retired middle relay.

The NOA Envoy profile separately mediates six configured MCP call/control paths as
part of its 16 MAS HTTP routes. See [NOA coverage](../../demos/docker-compose/noa/README.md).

## Enforcement and evidence

Native MCP uses the shared Go verifier and published reference-only CF request.
Audit records identify `protocol=mcp` and `item_kind=mcp.tool_call`; linked
observations report transport/application evidence separately from authorization.
Sender authorization does not prove receiver enforcement or universal non-bypassability.

## Limits and identity

The sender certificate binds its source; configured SLIM destinations and explicit
tool allow-lists limit permitted calls. The trusted host and its credentials remain
inside the enforcement boundary. See the [current sender contract](shadi-verifier.md).
Production MLS, security and Kubernetes qualification remain separate requirements.

The previous tools-only JSON-RPC-over-SLIM relay is available in Git history.
Its credentials, tests and capabilities do not qualify the current sender implementation.

## Verification and reproduction

Use `make demo name=noa adapter=shadi action=mcp-verify` with the configured live
stack for the native MCP check. The [NOA guide](../../demos/docker-compose/noa/README.md)
owns prerequisites and dated qualification evidence. The native host README owns
its local test commands and dependency limitations.

The retired `demo-mcp-verify` target and native relay image/test commands remain
unsupported. Use Git history to reproduce that historical implementation.
