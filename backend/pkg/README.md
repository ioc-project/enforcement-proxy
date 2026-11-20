<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Public Go packages

`cfenforcement` consumes CF-owned generated enforcement and audit APIs from the pinned upstream
module. It submits reference-only dispositions and appends audit records with committed receipt
validation. Adapters own bounded volatile retry queues in `internal/auditdelivery`; CFN owns storage.
There is no proxy database package, local append/read service or destination selector.

Public client suites live in `cfenforcement/tests/client` and `cfenforcement/tests/tls`.
Retry, validation and transport suites use the client APIs and explicit dialer dependencies. Run `go test ./pkg/cfenforcement/...`
from `backend` to include both; live CF checks live in `tests/integration/cfenforcement`.
