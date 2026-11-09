// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"errors"
	"strconv"
	"strings"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type AuditFlowServer struct {
	api.UnimplementedAuditFlowServiceServer
	svc bff.AuditFlowService
}

func NewAuditFlowServer(s bff.AuditFlowService) *AuditFlowServer { return &AuditFlowServer{svc: s} }

func flowPagination(size int32, token string) (int, int, error) {
	if size < 0 || size > 100 {
		return 0, 0, status.Error(codes.InvalidArgument, "page_size must be between 0 and 100")
	}
	if size == 0 {
		size = 10
	}
	offset := 0
	if token != "" {
		parsed, err := strconv.Atoi(token)
		if err != nil || parsed < 0 {
			return 0, 0, status.Error(codes.InvalidArgument, "page_token must be a non-negative offset")
		}
		offset = parsed
	}
	return int(size), offset, nil
}

func flowSelection(in *api.AuditFlowSelection) (req.AuditFlowQuery, error) {
	q := req.AuditFlowQuery{Search: in.GetSearch(), SourceAgentID: in.GetSourceAgentId(), DestinationAgentID: in.GetDestinationAgentId(), Protocol: in.GetProtocol(), MASID: in.GetMasId()}
	if _, ok := api.AppliedOutcome_name[int32(in.GetOutcome())]; !ok {
		return q, status.Error(codes.InvalidArgument, "unknown outcome")
	}
	if _, ok := api.DispositionAction_name[int32(in.GetDisposition())]; !ok {
		return q, status.Error(codes.InvalidArgument, "unknown disposition")
	}
	if in.GetUnspecifiedDispositionOnly() {
		if in.GetDisposition() != api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED {
			return q, status.Error(codes.InvalidArgument, "unspecified_disposition_only cannot be combined with a nonzero disposition")
		}
		q.Disposition = req.ActionUnspecified
	} else if in.GetDisposition() != api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED {
		q.Disposition = auditcodec.FromAction(in.GetDisposition())
	}
	if in.GetUnspecifiedOutcomeOnly() {
		if in.GetOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED {
			return q, status.Error(codes.InvalidArgument, "unspecified_outcome_only cannot be combined with a nonzero outcome")
		}
		q.Outcome = req.OutcomeUnspecified
	} else if in.GetOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED {
		q.Outcome = auditcodec.FromOutcome(in.GetOutcome())
	}
	return q, nil
}

func flowReadError(ctx context.Context, err error) error {
	if errors.Is(err, req.ErrStorageUnavailable) {
		return storageError(ctx, err)
	}
	if errors.Is(err, req.ErrNotFound) {
		return status.Error(codes.NotFound, "audit flow not found")
	}
	return status.Error(codes.Internal, "could not read audit flow evidence")
}

func flowIdentity(traceID string) error {
	if strings.TrimSpace(traceID) == "" {
		return status.Error(codes.InvalidArgument, "trace_id is required")
	}
	return nil
}

func (s *AuditFlowServer) ListAuditFlows(ctx context.Context, in *api.ListAuditFlowsRequest) (*api.ListAuditFlowsResponse, error) {
	q, err := flowSelection(in.GetSelection())
	if err != nil {
		return nil, err
	}
	q.PageSize, q.Offset, err = flowPagination(in.GetPageSize(), in.GetPageToken())
	if err != nil {
		return nil, err
	}
	page, err := s.svc.Store.ListAuditFlows(ctx, q)
	if err != nil {
		return nil, flowReadError(ctx, err)
	}
	out := &api.ListAuditFlowsResponse{TotalSize: page.Total, Flows: make([]*api.AuditFlowSummary, 0, len(page.Flows))}
	for _, summary := range page.Flows {
		out.Flows = append(out.Flows, flowSummaryToProto(summary))
	}
	if page.NextOffset > 0 {
		out.NextPageToken = strconv.Itoa(page.NextOffset)
	}
	return out, nil
}

func (s *AuditFlowServer) GetAuditFlowDetail(ctx context.Context, in *api.GetAuditFlowDetailRequest) (*api.GetAuditFlowDetailResponse, error) {
	if err := flowIdentity(in.GetTraceId()); err != nil {
		return nil, err
	}
	detail, err := s.svc.Store.GetAuditFlow(ctx, in.GetTraceId())
	if err != nil {
		return nil, flowReadError(ctx, err)
	}
	out := &api.GetAuditFlowDetailResponse{Summary: flowSummaryToProto(detail.Summary), Connections: make([]*api.AuditFlowConnection, 0, len(detail.Connections))}
	for _, c := range detail.Connections {
		out.Connections = append(out.Connections, &api.AuditFlowConnection{
			SourceAgentId: c.SourceAgentID, DestinationAgentId: c.DestinationAgentID, Protocol: c.Protocol, Route: c.Route,
			RecordCount: c.RecordCount, Outcomes: flowOutcomesToProto(c.Outcomes), UpstreamNotCalled: c.UpstreamNotCalled,
			UpstreamAttempted: c.UpstreamAttempted, UpstreamCompleted: c.UpstreamCompleted, UpstreamUnspecified: c.UpstreamUnspecified,
		})
	}
	return out, nil
}

func (s *AuditFlowServer) ListAuditFlowRecords(ctx context.Context, in *api.ListAuditFlowRecordsRequest) (*api.ListAuditFlowRecordsResponse, error) {
	if err := flowIdentity(in.GetTraceId()); err != nil {
		return nil, err
	}
	size, offset, err := flowPagination(in.GetPageSize(), in.GetPageToken())
	if err != nil {
		return nil, err
	}
	page, err := s.svc.Store.ListAuditFlowRecords(ctx, in.GetTraceId(), size, offset)
	if err != nil {
		return nil, flowReadError(ctx, err)
	}
	out := &api.ListAuditFlowRecordsResponse{TotalSize: page.Total, Records: make([]*api.AuditRecord, 0, len(page.Records))}
	for _, record := range page.Records {
		out.Records = append(out.Records, auditcodec.ToProto(record))
	}
	if page.NextOffset > 0 {
		out.NextPageToken = strconv.Itoa(page.NextOffset)
	}
	return out, nil
}

func flowOptionsToProto(options []req.FilterOption) []*api.AuditFilterOption {
	out := make([]*api.AuditFilterOption, 0, len(options))
	for _, option := range options {
		out = append(out, &api.AuditFilterOption{Value: option.Value, Count: option.Count})
	}
	return out
}

func (s *AuditFlowServer) ListAuditFlowFilters(ctx context.Context, in *api.ListAuditFlowFiltersRequest) (*api.ListAuditFlowFiltersResponse, error) {
	q, err := flowSelection(in.GetSelection())
	if err != nil {
		return nil, err
	}
	filters, err := s.svc.Store.AuditFlowFilters(ctx, q)
	if err != nil {
		return nil, flowReadError(ctx, err)
	}
	return &api.ListAuditFlowFiltersResponse{
		SourceAgents: flowOptionsToProto(filters.SourceAgents), DestinationAgents: flowOptionsToProto(filters.DestinationAgents),
		Protocols: flowOptionsToProto(filters.Protocols), MasIds: flowOptionsToProto(filters.MASIDs),
		Outcomes: flowOptionsToProto(filters.Outcomes), Dispositions: flowOptionsToProto(filters.Dispositions),
		Totals: &api.AuditFlowTotals{FlowCount: filters.Totals.FlowCount, RecordCount: filters.Totals.RecordCount, BlockedFlowCount: filters.Totals.BlockedFlowCount, DegradedFlowCount: filters.Totals.DegradedFlowCount},
	}, nil
}

func flowOutcomesToProto(c req.AuditFlowOutcomeCounts) *api.AuditFlowOutcomeCounts {
	return &api.AuditFlowOutcomeCounts{Allowed: c.Allowed, Blocked: c.Blocked, Degraded: c.Degraded, Unsupported: c.Unsupported, Unspecified: c.Unspecified}
}

func flowSummaryToProto(s req.AuditFlowSummary) *api.AuditFlowSummary {
	return &api.AuditFlowSummary{
		TraceId: s.TraceID, FirstRecordedAt: timestamppb.New(s.FirstRecordedAt), LastRecordedAt: timestamppb.New(s.LastRecordedAt),
		RecordCount: s.RecordCount, SpanCount: s.SpanCount, AgentIds: s.AgentIDs, Protocols: s.Protocols, MasIds: s.MASIDs,
		SourceAgentIds: s.SourceAgentIDs, DestinationAgentIds: s.DestinationAgentIDs,
		FirstSourceAgentId: s.FirstSourceAgentID, FirstDestinationAgentId: s.FirstDestinationAgentID, FirstRoute: s.FirstRoute,
		FirstProtocol: s.FirstProtocol, Outcomes: flowOutcomesToProto(s.Outcomes),
	}
}
