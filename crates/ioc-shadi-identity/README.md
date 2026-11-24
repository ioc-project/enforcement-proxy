<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# SHADi identity helper

`ioc-shadi-identity identity <agent-id> <seed-file>` prints the DID produced by
`shadi_identity::AgentIdentity::derive`, using the same pinned upstream library as
the trusted host's identity command. The seed file is read as UTF-8 without trimming.
The helper does not start a host, bind sockets or send application traffic.

Operators package this executable instead of the full SHADi host. Its dependency
graph excludes the host's AgentBridge, A2A, sandbox and SLIM RPC dependencies. The
pinned upstream identity library still brings native SLIM/MLS dependencies; this
separation does not remove them or replace the upstream cryptography.

Build and test from the repository root with the pinned Rust toolchain:

```sh
cargo build --locked --release -p ioc-shadi-identity
cargo test --locked -p ioc-shadi-identity
```

The operator Dockerfile builds this helper first. Its `shadi-runtime` target extends
the compiled dependency tree to build the transport host. Both operator targets
can be built without compiling the host transport stack.
