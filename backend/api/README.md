<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Generated external APIs

This directory contains generated OpenShell API bindings consumed by the middleware/controller.
Sources and pinned provenance are under `backend/third_party/openshell`; run `make proto-generate`
from the repository root. CF enforcement/audit APIs come from the pinned CF-owned Go module.
There are no proxy-owned audit, metrics or settings service schemas or generated servers.
