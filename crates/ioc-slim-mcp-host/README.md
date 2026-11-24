<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Native MCP Sender Host

Experimental MCP counterpart to the existing SHADi A2A sender verifier. It uses
the public `McpVerifier` extension at immutable revision
`39f0b849fa71b7beb124f762a75414010f180087` of
[`copasseron/slim-mcp-rust`](https://github.com/copasseron/slim-mcp-rust/tree/39f0b849fa71b7beb124f762a75414010f180087).
This is an unmerged fork dependency, not a released upstream capability. Cargo
fetches it from GitHub; no local patched checkout or sibling PoC is required.

## Upstream Dependency

As checked on 2026-10-21, [upstream PR #48](https://github.com/agntcy/slim-mcp-rust/pull/48)
is closed and unmerged. The pinned `McpVerifier` API is an experimental fork
extension, not a released or accepted upstream capability. Publishing our host
image does not change that status. No upstream acceptance or release date is claimed.

The fork is temporary PoC scaffolding.
[Follow-up #356](https://github.com/cisco-eti/ioc-scaling-enforcement-proxy/issues/356)
(Beads `ioc-scaling-enforcement-proxy-opy`) tracks replacing it, including
evaluation of another supported upstream integration
if that is preferable to upstreaming this API. See the
[temporary dependency decision](../../docs/dependencies.md#experimental-native-mcp-dependency).
Merging the PoC does not complete that follow-up.

For the verifier-extension path, the intended migration is:

1. Seek maintainer review of the minimal optional sender-verifier extension,
   including unchanged behavior for callers that do not opt in, bounded fail-closed
   decisions, metadata-only defaults, cancellation and protocol-error regression tests.
2. After upstream acceptance, select an official compatible AGNTCY release that
   contains the extension. Acceptance, merge and release are external prerequisites,
   not outcomes this repository can guarantee.
3. Replace the fork revision in `Cargo.toml`, regenerate `Cargo.lock` with Cargo,
   and rerun the native MCP tests, both architecture CI builds and real CF/OXP
   allow/block/correlation qualification before removing the experimental warning.

Until then, keep the exact tested revision and lockfile. Do not silently follow
the fork branch, switch to upstream `main`, or fall back to an unverified transport
if the verifier is unavailable. No SHADi fork or source change is part of this dependency.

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
    Core -.->|bounded volatile audit delivery| CFN[CFN audit storage]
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
The NOA demos' scoped [MCP ingress guard](../../backend/bpf/mcp_ingress/README.md)
protects the direct HTTP MCP backend. Earlier
[dated runs](../../demos/mini-kube/noa/docs/validation.md) record the formerly reachable
path. That packet boundary alone does not isolate every Python process or protect all
A2A backend/provider sockets. The new controller-generated native contained profile
adds the [node guard and IPC boundary](../../deployments/node-guard/README.md);
legacy Docker SHADi remains cooperative. Sender authorization alone does not establish
universal non-bypassability. Hosts and credential directories remain trusted.
Response/CFN audit delivery remains bounded and best effort.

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

## Prebuilt Image

When private-module CI and publication are enabled, a successful qualified
main-branch run publishes
`ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-slim-mcp-host` for
`linux/amd64` and `linux/arm64`. Tags follow the repository's date/short-SHA,
`sha-<full-commit>` and `latest` convention. Pin a commit tag or image digest
for reproducible deployments. These images remain experimental, not an upstream
MCP release or a production security qualification. Registry access follows the
GHCR package permissions; private packages require authenticated read access.

The same image runs `MCP_ROLE=client` or `MCP_ROLE=server`. Supply the existing
`/credentials/mcp.json`, TLS files and shared-secret mount; a client also needs
its private writable `/run/host` socket directory. No source checkout or Rust
compiler is needed in the consuming deployment.

The NOA demo builds `ioc-enforcement-slim-mcp-host:dev` in its default `images=local`
mode. `make demo name=noa adapter=shadi images=pull` explicitly fetches the published
image selected by `CF_REGISTRY` and `ENFORCEMENT_SLIM_MCP_HOST_TAG` (default `latest`)
without a native MCP Rust build. `SLIM_MCP_HOST_IMAGE` overrides the complete reference,
including a commit tag or digest. Use `build=false` to reuse already prepared local images;
digest references require pull or reuse. Implicit pull policy defaults to `never` after
the launcher's acquisition. Remove an older `.env` assignment of the local image when
registry/tag selectors should apply. See [image selection](../../deployments/images.md).
A PR branch does not publish images; this workflow publishes only after merge to main.
The [CI availability notice](../../scripts/README.md#ci-availability) records the
current publication gate; a green public workflow alone does not advance these images.
