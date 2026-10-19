package cfenforcement

import (
	"context"
	"log/slog"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

// AuditClient is the proxy-side seam for the future CFN audit-ingestion service.
// It is separate from disposition lookup and must not use GetDisposition to store evidence.
type AuditClient interface {
	AppendAuditRecord(context.Context, req.Record) error
}

type pendingAuditClient struct{ logger *slog.Logger }

func NewPendingAuditClient(logger *slog.Logger) AuditClient {
	if logger == nil {
		logger = slog.Default()
	}
	return &pendingAuditClient{logger: logger}
}

func (c *pendingAuditClient) AppendAuditRecord(ctx context.Context, record req.Record) error {
	// TODO: Connect to CFN through the expanded CF-owned enforcement contract
	// once its audit-ingestion gRPC service exists. This placeholder only logs;
	// returning nil does not acknowledge remote delivery or persistence.
	c.logger.WarnContext(ctx, "CFN audit-ingestion gRPC is not implemented; record was not sent", "audit_record_id", record.ID)
	return nil
}
