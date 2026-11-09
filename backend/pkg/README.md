# Public Go packages

`cfenforcement` consumes CF-owned generated enforcement and audit APIs from the pinned upstream
module. It submits reference-only dispositions and appends audit records with committed receipt
validation. Adapters own bounded volatile retry queues in `internal/auditdelivery`; CFN owns storage.
There is no proxy database package, local append/read service or destination selector.
