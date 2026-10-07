# Behavioral specifications

## Index

| Specification | Owns |
|---|---|
| [Traffic paths](traffic-paths.md) | Supported visibility, routing and protocol boundaries |
| [Enforcement contract](enforcement-contract.md) | Published CF request/response, metadata registry and proposed extensions |
| [Enforcement rules](enforcement-rules.md) | Apply, failure posture and transport lifecycle |
| [Request log](request-log.md) | Audit fields, capture/privacy, availability and loss semantics |
| [SHADi sender verifier](shadi-verifier.md) | Default sender-only adapter, mTLS identity binding, activity/send correlation and linked replies |
| [SLIM mediation](slim-mediation.md) | Relay modes, identity/MLS, denial and remaining protocol proof |
| [MCP mediation](mcp-mediation.md) | Native tools-only MCP/SLIM profile, denial and interoperability evidence |
| [Tracing contract](tracing-contract.md) | Deferred trace-export architecture; no current emitter |

## The two contracts

Enforcement is published by CF and consumed on main. Tracing is a deferred target with a draft on a
separate branch. Current traceparent propagation is not CF export. A proposed pre-decision content
path must be agreed with CF; it is not already implemented by either contract.

## Naming convention for contract namespaces

`ioc.cf.*` is fabric-owned; `ioc.proxy.v1` is the proxy-owned audit API. The proxy calls CF, not
individual CEs. A Proposed ADR or future field in this documentation is not part of a shipped proto.
