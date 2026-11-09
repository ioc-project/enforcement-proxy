// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

const auditFlowDecisionSQL = `response_observation IS NULL AND middleware_response_observation IS NULL`

const auditFlowOutcomeSQL = `count(*) FILTER (WHERE ` + auditFlowDecisionSQL + ` AND applied_outcome = 'allowed') AS allowed,
  count(*) FILTER (WHERE ` + auditFlowDecisionSQL + ` AND applied_outcome = 'blocked') AS blocked,
  count(*) FILTER (WHERE ` + auditFlowDecisionSQL + ` AND applied_outcome = 'degraded') AS degraded,
  count(*) FILTER (WHERE ` + auditFlowDecisionSQL + ` AND applied_outcome = 'unsupported') AS unsupported,
  count(*) FILTER (WHERE ` + auditFlowDecisionSQL + ` AND (applied_outcome IS NULL OR applied_outcome NOT IN ('allowed','blocked','degraded','unsupported'))) AS unspecified`

// Match Go strings.TrimSpace's Unicode whitespace set without changing IDs.
const auditFlowNonblankSQL = `trace_id IS NOT NULL AND btrim(trace_id, E'\u0009\u000a\u000b\u000c\u000d\u0020\u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000') <> ''`

const auditFlowSummarySQL = `SELECT trace_id,
  min(recorded_at) AS first_recorded_at, max(recorded_at) AS last_recorded_at,
  count(*) AS record_count, count(DISTINCT NULLIF(span_id, '')) AS span_count,
  jsonb_agg(DISTINCT source_agent_id) AS sources,
  jsonb_agg(DISTINCT destination_agent_id) AS destinations,
  jsonb_agg(DISTINCT protocol) AS protocols,
  jsonb_agg(DISTINCT mas_id) AS mas_ids,
  (array_agg(source_agent_id ORDER BY recorded_at, id))[1] AS first_source_agent_id,
  (array_agg(destination_agent_id ORDER BY recorded_at, id))[1] AS first_destination_agent_id,
  (array_agg(route ORDER BY recorded_at, id))[1] AS first_route,
  (array_agg(protocol ORDER BY recorded_at, id))[1] AS first_protocol,
  ` + auditFlowOutcomeSQL + ` FROM (` + applicationRecordsSQL + `) flow_records WHERE ` + auditFlowNonblankSQL

type auditFlowRow struct {
	TraceID                                                                string
	FirstRecordedAt, LastRecordedAt                                        time.Time
	RecordCount, SpanCount                                                 int64
	Sources, Destinations, Protocols, MASIDs                               json.RawMessage
	FirstSourceAgentID, FirstDestinationAgentID, FirstRoute, FirstProtocol string
	req.AuditFlowOutcomeCounts                                             `gorm:"embedded"`
}

func flowStrings(raw ...json.RawMessage) []string {
	unique := map[string]bool{}
	for _, data := range raw {
		var items []string
		_ = json.Unmarshal(data, &items)
		for _, item := range items {
			if item != "" {
				unique[item] = true
			}
		}
	}
	out := make([]string, 0, len(unique))
	for item := range unique {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

func (row auditFlowRow) summary() req.AuditFlowSummary {
	return req.AuditFlowSummary{
		TraceID: row.TraceID, FirstRecordedAt: row.FirstRecordedAt, LastRecordedAt: row.LastRecordedAt,
		RecordCount: row.RecordCount, SpanCount: row.SpanCount,
		AgentIDs: flowStrings(row.Sources, row.Destinations), Protocols: flowStrings(row.Protocols), MASIDs: flowStrings(row.MASIDs),
		SourceAgentIDs: flowStrings(row.Sources), DestinationAgentIDs: flowStrings(row.Destinations),
		FirstSourceAgentID: row.FirstSourceAgentID, FirstDestinationAgentID: row.FirstDestinationAgentID,
		FirstRoute: row.FirstRoute, FirstProtocol: row.FirstProtocol, Outcomes: row.AuditFlowOutcomeCounts,
	}
}

// Outcomes/dispositions describe decisions, never independent reply records.
func auditFlowDecisionGuard(column, prefix string) string {
	if column == "applied_outcome" || column == "returned_disposition" {
		return prefix + "response_observation IS NULL AND " + prefix + "middleware_response_observation IS NULL AND "
	}
	return ""
}

// Historical empty/unknown enums share the unspecified bucket in all selectors.
func auditFlowEnumSQL(column string) string {
	switch strings.TrimPrefix(column, "r.") {
	case "applied_outcome":
		return "CASE WHEN " + column + " IN ('allowed','blocked','degraded','unsupported') THEN " + column + " ELSE 'unspecified' END"
	case "returned_disposition":
		return "CASE WHEN " + column + " IN ('allow','block','modify','inject') THEN " + column + " ELSE 'unspecified' END"
	default:
		return column
	}
}

// Select matching groups without removing nonmatching members from aggregates.
func auditFlowSelection(q req.AuditFlowQuery) (string, []any) {
	predicates := []string{}
	args := []any{}
	if search := strings.TrimSpace(q.Search); search != "" {
		pattern := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(search))
		predicates = append(predicates, `bool_or(lower(concat_ws(' ', trace_id, span_id, id, mediation_item_id, episode_urn, mas_id, source_agent_id, destination_agent_id, protocol, route, item_kind, operating_model, COALESCE(middleware_authorization -> 'context', middleware_response_observation -> 'context')::text)) LIKE ?)`)
		args = append(args, "%"+pattern+"%")
	}
	for _, filter := range []struct{ column, value string }{
		{"source_agent_id", q.SourceAgentID}, {"destination_agent_id", q.DestinationAgentID},
		{"protocol", q.Protocol}, {"mas_id", q.MASID}, {"applied_outcome", string(q.Outcome)},
		{"returned_disposition", string(q.Disposition)},
	} {
		if filter.value != "" {
			predicates = append(predicates, "bool_or("+auditFlowDecisionGuard(filter.column, "")+"("+auditFlowEnumSQL(filter.column)+") = ?)")
			args = append(args, filter.value)
		}
	}
	sql := auditFlowSummarySQL + " GROUP BY trace_id"
	if len(predicates) != 0 {
		sql += " HAVING " + strings.Join(predicates, " AND ")
	}
	return sql, args
}

func (r *Repository) ListAuditFlows(ctx context.Context, q req.AuditFlowQuery) (req.AuditFlowPage, error) {
	if err := r.ensure(ctx); err != nil {
		return req.AuditFlowPage{}, err
	}
	sql, args := auditFlowSelection(q)
	var page req.AuditFlowPage
	if err := r.db.WithContext(ctx).Raw("SELECT count(*) FROM ("+sql+") AS matching_flows", args...).Scan(&page.Total).Error; err != nil {
		return page, err
	}
	var rows []auditFlowRow
	size := auditFlowPageSize(q.PageSize)
	queryArgs := append(append([]any{}, args...), size+1, q.Offset)
	if err := r.db.WithContext(ctx).Raw(sql+" ORDER BY first_recorded_at DESC, trace_id DESC LIMIT ? OFFSET ?", queryArgs...).Scan(&rows).Error; err != nil {
		return page, err
	}
	if len(rows) > size {
		rows = rows[:size]
		page.NextOffset = q.Offset + size
	}
	page.Flows = make([]req.AuditFlowSummary, 0, len(rows))
	for _, row := range rows {
		page.Flows = append(page.Flows, row.summary())
	}
	return page, nil
}

func (r *Repository) GetAuditFlow(ctx context.Context, traceID string) (req.AuditFlowDetail, error) {
	if err := r.ensure(ctx); err != nil {
		return req.AuditFlowDetail{}, err
	}
	var rows []auditFlowRow
	err := r.db.WithContext(ctx).Raw(auditFlowSummarySQL+" AND trace_id = ? GROUP BY trace_id", traceID).Scan(&rows).Error
	if err != nil {
		return req.AuditFlowDetail{}, err
	}
	if len(rows) == 0 {
		return req.AuditFlowDetail{}, req.ErrNotFound
	}
	type connectionRow struct {
		SourceAgentID, DestinationAgentID, Protocol, Route                           string
		RecordCount                                                                  int64
		req.AuditFlowOutcomeCounts                                                   `gorm:"embedded"`
		UpstreamNotCalled, UpstreamAttempted, UpstreamCompleted, UpstreamUnspecified int64
	}
	var connections []connectionRow
	err = r.db.WithContext(ctx).Raw(`SELECT source_agent_id, destination_agent_id, protocol, route, count(*) AS record_count,
    `+auditFlowOutcomeSQL+`,
    count(*) FILTER (WHERE `+auditFlowDecisionSQL+` AND upstream_invocation = 'not_called') AS upstream_not_called,
    count(*) FILTER (WHERE `+auditFlowDecisionSQL+` AND upstream_invocation = 'attempted') AS upstream_attempted,
    count(*) FILTER (WHERE `+auditFlowDecisionSQL+` AND upstream_invocation = 'completed') AS upstream_completed,
    count(*) FILTER (WHERE `+auditFlowDecisionSQL+` AND (upstream_invocation IS NULL OR upstream_invocation NOT IN ('not_called','attempted','completed'))) AS upstream_unspecified
    FROM (`+applicationRecordsSQL+`) flow_records WHERE trace_id = ? GROUP BY source_agent_id, destination_agent_id, protocol, route
    ORDER BY source_agent_id, destination_agent_id, protocol, route`, traceID).Scan(&connections).Error
	if err != nil {
		return req.AuditFlowDetail{}, err
	}
	detail := req.AuditFlowDetail{Summary: rows[0].summary(), Connections: make([]req.AuditFlowConnection, 0, len(connections))}
	for _, connection := range connections {
		detail.Connections = append(detail.Connections, req.AuditFlowConnection{
			SourceAgentID: connection.SourceAgentID, DestinationAgentID: connection.DestinationAgentID,
			Protocol: connection.Protocol, Route: connection.Route, RecordCount: connection.RecordCount,
			Outcomes: connection.AuditFlowOutcomeCounts, UpstreamNotCalled: connection.UpstreamNotCalled,
			UpstreamAttempted: connection.UpstreamAttempted, UpstreamCompleted: connection.UpstreamCompleted,
			UpstreamUnspecified: connection.UpstreamUnspecified,
		})
	}
	return detail, nil
}

func (r *Repository) AuditFlowFilters(ctx context.Context, q req.AuditFlowQuery) (req.AuditFlowFilters, error) {
	if err := r.ensure(ctx); err != nil {
		return req.AuditFlowFilters{}, err
	}
	sql, args := auditFlowSelection(q)
	var filters req.AuditFlowFilters
	err := r.db.WithContext(ctx).Raw(`WITH matching_flows AS (`+sql+`) SELECT count(*) AS flow_count,
    coalesce(sum(record_count), 0) AS record_count,
    count(*) FILTER (WHERE blocked > 0) AS blocked_flow_count,
    count(*) FILTER (WHERE degraded > 0) AS degraded_flow_count FROM matching_flows`, args...).Scan(&filters.Totals).Error
	if err != nil {
		return filters, err
	}
	for _, option := range []struct {
		column string
		target *[]req.FilterOption
	}{
		{"source_agent_id", &filters.SourceAgents}, {"destination_agent_id", &filters.DestinationAgents},
		{"protocol", &filters.Protocols}, {"mas_id", &filters.MASIDs},
		{"applied_outcome", &filters.Outcomes}, {"returned_disposition", &filters.Dispositions},
	} {
		valueSQL := auditFlowEnumSQL("r." + option.column)
		err = r.db.WithContext(ctx).Raw(`WITH matching_flows AS (`+sql+`) SELECT `+valueSQL+` AS value,
      count(DISTINCT r.trace_id) AS count FROM (`+applicationRecordsSQL+`) r JOIN matching_flows USING (trace_id)
      WHERE `+auditFlowDecisionGuard(option.column, "r.")+`(`+valueSQL+`) <> '' GROUP BY `+valueSQL+` ORDER BY count DESC, value`, args...).Scan(option.target).Error
		if err != nil {
			return req.AuditFlowFilters{}, err
		}
	}
	return filters, nil
}

func auditFlowPageSize(size int) int {
	if size <= 0 {
		return 10
	}
	if size > 100 {
		return 100
	}
	return size
}

func (r *Repository) ListAuditFlowRecords(ctx context.Context, traceID string, size, offset int) (req.Page, error) {
	if err := r.ensure(ctx); err != nil {
		return req.Page{}, err
	}
	db := r.db.WithContext(ctx).Model(&AuditRecord{}).Where("trace_id = ?", traceID)
	page := req.Page{Records: []req.Record{}}
	if err := db.Count(&page.Total).Error; err != nil {
		return page, err
	}
	if page.Total == 0 {
		return page, req.ErrNotFound
	}
	size = auditFlowPageSize(size)
	var rows []AuditRecord
	if err := db.Order("recorded_at ASC, id ASC").Limit(size + 1).Offset(offset).Find(&rows).Error; err != nil {
		return page, err
	}
	if len(rows) > size {
		rows = rows[:size]
		page.NextOffset = offset + size
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	forms, err := r.injectedForms(ctx, ids)
	if err != nil {
		return page, err
	}
	for _, row := range rows {
		page.Records = append(page.Records, fromModel(row, forms[row.ID]))
	}
	return page, nil
}

var _ req.AuditFlowReader = (*Repository)(nil)
