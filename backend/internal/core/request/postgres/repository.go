package postgres

import (
	"context"
	"errors"
	"fmt"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"gorm.io/gorm"
)

type Repository struct{ db *gorm.DB }

func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }
func (r *Repository) Create(ctx context.Context, record req.Record) error {
	m := toModel(record)
	return r.db.WithContext(ctx).Create(&m).Error
}
func (r *Repository) Update(ctx context.Context, record req.Record) error {
	m := toModel(record)
	return r.db.WithContext(ctx).Save(&m).Error
}
func (r *Repository) Get(ctx context.Context, id string) (req.Record, error) {
	var m AuditRecord
	err := r.db.WithContext(ctx).First(&m, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return req.Record{}, ErrNotFound
	}
	return fromModel(m), err
}
func (r *Repository) List(ctx context.Context, q req.Query) (req.Page, error) {
	db := r.db.WithContext(ctx).Model(&AuditRecord{})
	if q.TraceID != "" {
		db = db.Where("trace_id = ?", q.TraceID)
	}
	if q.SourceAgentID != "" {
		db = db.Where("source_agent_id = ?", q.SourceAgentID)
	}
	if q.DestinationAgentID != "" {
		db = db.Where("destination_agent_id = ?", q.DestinationAgentID)
	}
	if q.Disposition != "" {
		db = db.Where("returned_disposition = ?", q.Disposition)
	}
	if q.Outcome != "" {
		db = db.Where("applied_outcome = ?", q.Outcome)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return req.Page{}, err
	}
	size := q.PageSize
	if size <= 0 || size > 100 {
		size = 50
	}
	var rows []AuditRecord
	if err := db.Order("recorded_at desc, id desc").Offset(q.Offset).Limit(size + 1).Find(&rows).Error; err != nil {
		return req.Page{}, err
	}
	p := req.Page{Total: total}
	if len(rows) > size {
		rows = rows[:size]
		p.NextOffset = q.Offset + size
	}
	for _, m := range rows {
		p.Records = append(p.Records, fromModel(m))
	}
	return p, nil
}
func (r *Repository) Filters(ctx context.Context) (req.Filters, error) {
	sourceAgents, err := r.options(ctx, "source_agent_id")
	if err != nil {
		return req.Filters{}, err
	}
	destinationAgents, err := r.options(ctx, "destination_agent_id")
	if err != nil {
		return req.Filters{}, err
	}
	dispositions, err := r.options(ctx, "returned_disposition")
	if err != nil {
		return req.Filters{}, err
	}
	outcomes, err := r.options(ctx, "applied_outcome")
	if err != nil {
		return req.Filters{}, err
	}
	return req.Filters{SourceAgents: sourceAgents, DestinationAgents: destinationAgents, Dispositions: dispositions, Outcomes: outcomes}, nil
}

func (r *Repository) options(ctx context.Context, column string) ([]req.FilterOption, error) {
	switch column {
	case "source_agent_id", "destination_agent_id", "returned_disposition", "applied_outcome":
	default:
		return nil, fmt.Errorf("options: unknown column %q", column)
	}
	type row struct {
		Value string
		Count int64
	}
	var rows []row
	if err := r.db.WithContext(ctx).Model(&AuditRecord{}).Select(column + " AS value, count(*) AS count").Where(column + " <> ''").Group(column).Order("count DESC, value ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]req.FilterOption, 0, len(rows))
	for _, row := range rows {
		out = append(out, req.FilterOption{Value: row.Value, Count: row.Count})
	}
	return out, nil
}

var ErrNotFound = errors.New("audit record not found")
