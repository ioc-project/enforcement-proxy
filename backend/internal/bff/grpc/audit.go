// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"errors"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type AuditServer struct {
	api.UnimplementedAuditServiceServer
	svc    bff.AuditService
	writer req.Writer
}

func NewAuditServer(s bff.AuditService, writer req.Writer) *AuditServer {
	return &AuditServer{svc: s, writer: writer}
}
func (s *AuditServer) ListAuditRecords(ctx context.Context, in *api.ListAuditRecordsRequest) (*api.AuditRecordPage, error) {
	offset := 0
	if token := in.GetPageToken(); token != "" {
		var err error
		offset, err = strconv.Atoi(token)
		if err != nil || offset < 0 {
			return nil, status.Error(codes.InvalidArgument, "page_token must be a non-negative offset")
		}
	}
	query := req.Query{TraceID: in.GetTraceId(), SpanID: in.GetSpanId(), Search: in.GetSearch(), SourceAgentID: in.GetSourceAgentId(), DestinationAgentID: in.GetDestinationAgentId(), PageSize: int(in.GetPageSize()), Offset: offset}
	query.AuthorizationRecordID = in.GetAuthorizationRecordId()
	if in.GetUnspecifiedDispositionOnly() {
		if in.GetDisposition() != api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED {
			return nil, status.Error(codes.InvalidArgument, "unspecified_disposition_only cannot be combined with a nonzero disposition")
		}
		query.Disposition = req.ActionUnspecified
	} else if in.GetDisposition() != api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED {
		query.Disposition = auditcodec.FromAction(in.GetDisposition())
	}
	if in.GetOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED {
		query.Outcome = auditcodec.FromOutcome(in.GetOutcome())
	}
	page, err := s.svc.List(ctx, query)
	if err != nil {
		return nil, storageError(ctx, err)
	}
	out := &api.AuditRecordPage{TotalSize: page.Total}
	for _, r := range page.Records {
		out.Records = append(out.Records, auditcodec.ToProto(r))
	}
	if page.NextOffset > 0 {
		out.NextPageToken = strconv.Itoa(page.NextOffset)
	}
	return out, nil
}
func (s *AuditServer) GetAuditRecord(ctx context.Context, in *api.GetAuditRecordRequest) (*api.AuditRecord, error) {
	r, err := s.svc.Get(ctx, in.GetAuditRecordId())
	if err != nil {
		if !errors.Is(err, req.ErrNotFound) {
			return nil, storageError(ctx, err)
		}
		return nil, status.Error(codes.NotFound, err.Error())
	}
	return auditcodec.ToProto(r), nil
}
func (s *AuditServer) ListAuditFilters(ctx context.Context, _ *api.ListAuditFiltersRequest) (*api.AuditFilters, error) {
	f, err := s.svc.Filters(ctx)
	if err != nil {
		return nil, storageError(ctx, err)
	}
	out := &api.AuditFilters{}
	for _, v := range f.SourceAgents {
		out.SourceAgents = append(out.SourceAgents, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	for _, v := range f.DestinationAgents {
		out.DestinationAgents = append(out.DestinationAgents, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	for _, v := range f.Dispositions {
		out.Dispositions = append(out.Dispositions, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	for _, v := range f.Outcomes {
		out.Outcomes = append(out.Outcomes, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	return out, nil
}

func (s *AuditServer) AppendAuditRecord(ctx context.Context, in *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	if s.writer == nil {
		return nil, status.Error(codes.FailedPrecondition, "audit writer is not configured")
	}
	record, err := auditcodec.FromProto(in.GetRecord())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if err := s.writer.Create(ctx, record); err != nil {
		if errors.Is(err, req.ErrAlreadyExists) {
			return nil, status.Error(codes.AlreadyExists, err.Error())
		}
		return nil, storageError(ctx, err)
	}
	return &api.AppendAuditRecordResponse{AuditRecordId: record.ID}, nil
}
