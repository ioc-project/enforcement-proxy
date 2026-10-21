# Native MCP Sender Host

Experimental MCP counterpart to the existing SHADi A2A sender verifier. It uses
the public `McpVerifier` extension at immutable revision
`39f0b849fa71b7beb124f762a75414010f180087` of
[`copasseron/slim-mcp-rust`](https://github.com/copasseron/slim-mcp-rust/tree/39f0b849fa71b7beb124f762a75414010f180087).
This is an unmerged fork dependency, not a released upstream capability. Cargo
fetches it from GitHub; no local patched checkout or sibling PoC is required.

The standalone workspace isolates native MCP's SLIM 2.0 dependencies from A2A's
existing 2.3 bindings. Both reuse `ioc-shadi-verifier` for bounded, fail-closed
mTLS authorization and best-effort linked response reporting.

```mermaid
flowchart LR
    Agent[NOA MCP client] -->|stdio byte shim| UDS[Private Unix socket]
    UDS --> Sender[Trusted native MCP sender]
    Sender -->|references, mTLS /evaluate| Core[Existing Go adapter / CF]
    Core -->|explicit allow only| Sender
    Sender -->|MCP over SLIM / mTLS| Receiver[Native MCP destination]
    Receiver -->|Streamable HTTP| Tools[Existing NOA MCP tools]
    Sender -.->|linked reply /observations| Core
    Core -.-> Journal[Existing journal / PostgreSQL / Explorer]
```

`MCP_ROLE=client` reads `/credentials/mcp.json`, accepts MCP on
`/run/host/mcp.sock`, and gates only `tools/call` before SLIM publication.
Initialization/discovery are not authorization decisions. The certificate binds
the source; configured SLIM destination and explicit per-source tool allow-lists
bind the target. Tool arguments are not sent to the authorization API.
Both MCP sides negotiate `2025-11-25`; the NOA Python client explicitly uses
FastMCP's handshake mode instead of its newer sessionless discovery protocol.
The native SLIM demo identity is a shared secret plus mTLS, not a claim of DID
or MLS enforcement for MCP.

`MCP_ROLE=server` receives native SLIM sessions and forwards to the configured
NOA Streamable HTTP endpoint. Its `mcp.tool.received` log is independent
destination evidence, not a fabricated receiver authorization record.

The activity trace/span comes from the SDK's `_meta.traceparent`; missing or
invalid references fail closed. A real child send span is retained separately.
Optional SDK session and event IDs are forwarded as registered references. No
session ID is invented, no OXP publication occurs in the reusable host, and the
CF protobuf remains unchanged.

Limits: tools-only sender gate, no receiver gate, no MLS claim, no LLM coverage.
The NOA demo does not isolate every Python process from all network paths: its
existing direct HTTP MCP endpoint remains reachable. This proves configured
mediation, not universal non-bypassability. Hosts and credential directories are
trusted. Response/journal delivery remains bounded and best effort.

Cancellation while queued removes only that call. Cancellation or timeout during
an active call invalidates its upstream MCP session, preventing a pending SLIM
authorization from publishing a late approval. Reconnect the MCP client after
active cancellation; other clients' sessions are unaffected. Once a call has
been published, cancellation is best effort and does not undo remote execution.

Received JSON-RPC errors retain their original code, message and data for the
caller. Like tool-level `isError` results, they are captured as completed
`remote_error` observations under the existing redaction/size policy. Connection
failures remain attempted/`transport_error`; timeout and cancellation use their
own classifications. A received protocol error is not a successful tool execution.

Build: `docker build -f deployments/docker/Dockerfile.ioc-slim-mcp-host .`.
Tests and Clippy run during the image build.
