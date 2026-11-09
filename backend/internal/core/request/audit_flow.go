// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package request

import (
	"context"
	"time"
)

type AuditFlowQuery struct {
	Search, SourceAgentID, DestinationAgentID, Protocol, MASID string
	Outcome                                                    Outcome
	Disposition                                                Action
	PageSize, Offset                                           int
}

type AuditFlowOutcomeCounts struct {
	Allowed, Blocked, Degraded, Unsupported, Unspecified int64
}

type AuditFlowSummary struct {
	TraceID                                                                string
	FirstRecordedAt, LastRecordedAt                                        time.Time
	RecordCount, SpanCount                                                 int64
	AgentIDs, Protocols, MASIDs                                            []string
	SourceAgentIDs, DestinationAgentIDs                                    []string
	FirstSourceAgentID, FirstDestinationAgentID, FirstRoute, FirstProtocol string
	Outcomes                                                               AuditFlowOutcomeCounts
}

type AuditFlowPage struct {
	Flows      []AuditFlowSummary
	Total      int64
	NextOffset int
}

type AuditFlowConnection struct {
	SourceAgentID, DestinationAgentID, Protocol, Route                           string
	RecordCount                                                                  int64
	Outcomes                                                                     AuditFlowOutcomeCounts
	UpstreamNotCalled, UpstreamAttempted, UpstreamCompleted, UpstreamUnspecified int64
}

type AuditFlowDetail struct {
	Summary     AuditFlowSummary
	Connections []AuditFlowConnection
}

type AuditFlowTotals struct {
	FlowCount, RecordCount, BlockedFlowCount, DegradedFlowCount int64
}

type AuditFlowFilters struct {
	SourceAgents, DestinationAgents, Protocols, MASIDs, Outcomes, Dispositions []FilterOption
	Totals                                                                     AuditFlowTotals
}

type AuditFlowReader interface {
	ListAuditFlows(context.Context, AuditFlowQuery) (AuditFlowPage, error)
	GetAuditFlow(context.Context, string) (AuditFlowDetail, error)
	AuditFlowFilters(context.Context, AuditFlowQuery) (AuditFlowFilters, error)
	ListAuditFlowRecords(context.Context, string, int, int) (Page, error)
}
