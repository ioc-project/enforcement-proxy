// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"fmt"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"gorm.io/gorm"
)

// Metrics counts only rows that reached PostgreSQL. Journal drops are not
// represented in this table and must be monitored at the writer.
func (r *Repository) Metrics(ctx context.Context, start, end time.Time, bucket string) (req.Metrics, error) {
	if err := r.ensure(ctx); err != nil {
		return req.Metrics{}, err
	}
	if !start.Before(end) {
		return req.Metrics{}, fmt.Errorf("metrics: start must precede end")
	}
	if bucket != "hour" && bucket != "day" {
		return req.Metrics{}, fmt.Errorf("metrics: unsupported bucket %q", bucket)
	}
	base := func() *gorm.DB {
		return r.db.WithContext(ctx).Table("("+applicationMetricsSQL+") AS decisions").
			Where("recorded_at >= ? AND recorded_at <= ?", start, end)
	}
	var result req.Metrics
	if err := base().Count(&result.ObservedRecords).Error; err != nil {
		return req.Metrics{}, err
	}
	var err error
	if result.Outcomes, err = metricCounts(base(), "applied_outcome"); err != nil {
		return req.Metrics{}, err
	}
	if result.Dispositions, err = metricCounts(base(), "returned_disposition"); err != nil {
		return req.Metrics{}, err
	}
	if result.UpstreamInvocations, err = metricCounts(base(), "upstream_invocation"); err != nil {
		return req.Metrics{}, err
	}
	if result.Protocols, err = metricCounts(base(), "protocol"); err != nil {
		return req.Metrics{}, err
	}
	step := time.Hour
	if bucket == "day" {
		step = 24 * time.Hour
	}
	seconds := int64(step / time.Second)
	var rows []struct {
		Epoch int64
		Count int64
	}
	if err := base().Select("(floor(extract(epoch FROM recorded_at) / ?) * ?)::bigint AS epoch, count(*) AS count", seconds, seconds).
		Group("epoch").Order("epoch").Scan(&rows).Error; err != nil {
		return req.Metrics{}, err
	}
	counts := make(map[time.Time]int64, len(rows))
	for _, row := range rows {
		counts[time.Unix(row.Epoch, 0).UTC()] = row.Count
	}
	for point := start.UTC().Truncate(step); !point.After(end); point = point.Add(step) {
		result.Timeline = append(result.Timeline, req.MetricBucket{Start: point, Count: counts[point]})
	}
	return result, nil
}

func metricCounts(db *gorm.DB, column string) ([]req.MetricCount, error) {
	switch column {
	case "applied_outcome", "returned_disposition", "upstream_invocation", "protocol":
	default:
		return nil, fmt.Errorf("metrics: unknown column %q", column)
	}
	var rows []req.MetricCount
	expression := "COALESCE(NULLIF(" + column + ", ''), 'unspecified')"
	if err := db.Select(expression + " AS value, count(*) AS count").Group("value").Order("count DESC, value ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// Authorization is immutable. Count it once, using a fully correlated host
// confirmation when available (even if that confirmation arrived after the window).
// Older reply-only hosts and lost confirmations retain an unspecified outcome.
const applicationMetricsSQL = `SELECT * FROM (` + applicationRecordsSQL + `) decisions WHERE response_observation IS NULL AND middleware_response_observation IS NULL`

// Shared by metrics and flows; raw evidence remains separately readable.
const applicationRecordsSQL = `
SELECT a.id, a.recorded_at, a.trace_id, a.span_id, a.mediation_item_id,
       a.episode_urn, a.mas_id, a.source_agent_id, a.destination_agent_id,
       a.protocol, a.route, a.item_kind, a.operating_model,
       a.authorization, a.response_observation, a.middleware_authorization,
       a.middleware_response_observation, a.returned_disposition,
       COALESCE(c.applied_outcome, a.applied_outcome) AS applied_outcome,
       COALESCE(c.upstream_invocation, a.upstream_invocation) AS upstream_invocation
FROM audit_records a
LEFT JOIN LATERAL (
 SELECT r.applied_outcome, r.upstream_invocation FROM audit_records r
 WHERE a.authorization IS NOT NULL
   AND r.response_observation IS NOT NULL
   AND r.response_observation ->> 'authorization_record_id' = a.id
   AND r.applied_outcome IN ('allowed', 'blocked', 'degraded', 'unsupported')
   AND r.mas_id = a.mas_id AND r.source_agent_id = a.source_agent_id
   AND r.destination_agent_id = a.destination_agent_id
   AND r.trace_id = a.trace_id AND r.span_id = a.span_id
   AND r.protocol = a.protocol AND r.route = a.route
   AND r.returned_disposition = a.returned_disposition
   AND r.degradation_reason = a.degradation_reason
   AND r.response_observation -> 'authorization' ->> 'evaluation_id' = a.authorization ->> 'evaluation_id'
   AND r.response_observation -> 'authorization' ->> 'message_id' = a.authorization ->> 'message_id'
   AND r.response_observation -> 'authorization' ->> 'send_trace_id' = a.authorization ->> 'send_trace_id'
   AND r.response_observation -> 'authorization' ->> 'send_span_id' = a.authorization ->> 'send_span_id'
 ORDER BY r.recorded_at, r.id LIMIT 1
) c ON TRUE`
