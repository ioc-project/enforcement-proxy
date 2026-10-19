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
		return r.db.WithContext(ctx).Model(&AuditRecord{}).
			Where("response_observation IS NULL").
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
