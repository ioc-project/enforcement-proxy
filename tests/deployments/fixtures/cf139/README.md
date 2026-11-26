<!-- Copyright (c) 2026 Cisco Systems, Inc. and its affiliates -->
<!-- SPDX-License-Identifier: Apache-2.0 -->

# CF deployment contract fixture

`compose.yaml` and `env.sample` are copies of `deploy/docker-compose.yml`
and `.env.example` from ioc-project/cognition-fabric at
`90383c4add84dc22c44009cbdaf1e43db78efacd` (PR #139, 2026-11-26).
Only trailing whitespace is normalized. The environment contains upstream sample values only. Tests render in a temporary
checkout; they do not start containers or read the operator's local `.env`.
