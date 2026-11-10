// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	cfapi "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	cfaudit "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/audit"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// CF owns the limits and validation used by every audit producer.
const MaxAuditCaptureBytes = cfaudit.MaxProxyFormBytes
const MaxAuditRequestBytes = cfaudit.MaxProxyRequestBytes

type AuditClient interface {
	AppendAuditRecord(context.Context, req.Record) error
}
type auditAppender interface {
	appendAuditRecord(context.Context, *cfapi.AppendAuditRecordRequest) error
}

func auditRequest(record req.Record) (*cfapi.AppendAuditRecordRequest, error) {
	if record.MiddlewareAuthorization != nil || record.MiddlewareResponseObservation != nil {
		return nil, status.Error(codes.Unimplemented, "pinned CFN audit contract does not support OpenShell middleware observations")
	}
	if _, err := auditcodec.Validate(record); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	wire := auditcodec.ToProto(record)
	if err := cfaudit.ValidateProxyRecord(wire); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	request := &cfapi.AppendAuditRecordRequest{Record: wire}
	if proto.Size(request) > MaxAuditRequestBytes {
		return nil, status.Error(codes.InvalidArgument, "audit append exceeds CF request limit")
	}
	return request, nil
}

func (c *retryingClient) ValidateAuditDestination() error {
	if c.config.Address == "" {
		return status.Error(codes.FailedPrecondition, "CF_ENFORCEMENT_ADDRESS is required for CFN audit delivery")
	}
	return nil
}

func (c *retryingClient) AppendAuditRecord(ctx context.Context, record req.Record) error {
	if err := c.ValidateAuditDestination(); err != nil {
		return err
	}
	ctx, cancel := auditContext(ctx, timeoutOrDefault(c.config.Timeout))
	defer cancel()
	wire, err := auditRequest(record)
	if err != nil {
		return err
	}
	connected, err := c.connection(ctx)
	if err != nil {
		return err
	}
	appender, ok := connected.(auditAppender)
	if !ok {
		return status.Error(codes.Unimplemented, "CF client does not support audit append")
	}
	return appender.appendAuditRecord(ctx, wire)
}

func (c *client) AppendAuditRecord(ctx context.Context, record req.Record) error {
	wire, err := auditRequest(record)
	if err != nil {
		return err
	}
	ctx, cancel := auditContext(ctx, c.timeout)
	defer cancel()
	return c.appendAuditRecord(ctx, wire)
}

func (c *client) appendAuditRecord(ctx context.Context, request *cfapi.AppendAuditRecordRequest) error {
	started := time.Now()
	response, err := c.rpc.AppendAuditRecord(ctx, request)
	if status.Code(err) == codes.AlreadyExists {
		err = status.Error(codes.Unknown, "CFN returned ALREADY_EXISTS without a committed receipt")
	}
	if err == nil && (response.GetAuditRecordId() == "" || response.GetAuditRecordId() != request.Record.AuditRecordId) {
		err = status.Error(codes.Unknown, "CFN append returned a missing or mismatched receipt ID")
	}
	// Never log captures, metadata or complete RPC payloads on the audit path.
	if err != nil {
		slog.WarnContext(ctx, "CFN audit append failed", "audit_record_id", request.Record.AuditRecordId, "error_code", status.Code(err).String())
		return fmt.Errorf("CFN audit append: %w", err)
	}
	slog.InfoContext(ctx, "CFN audit record committed", "audit_record_id", response.AuditRecordId, "duration_ms", time.Since(started).Milliseconds())
	return nil
}

// The delivery worker supplies AUDIT_RPC_TIMEOUT. The disposition timeout is
// only a fallback for direct callers without a deadline.
func auditContext(ctx context.Context, fallback time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, timeoutOrDefault(fallback))
}
