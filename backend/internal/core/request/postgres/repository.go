// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"strings"
	"sync"
	"time"
)

type Repository struct {
	db      *gorm.DB
	mu      sync.Mutex
	open    func(context.Context) (*gorm.DB, error)
	opening chan struct{}
	closed  bool
}

func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }
func (r *Repository) Create(ctx context.Context, record req.Record) error {
	if err := r.ensure(ctx); err != nil {
		return err
	}
	m := toModel(record)
	canonical, err := proto.MarshalOptions{Deterministic: true}.Marshal(auditcodec.ToProto(record))
	if err != nil {
		return fmt.Errorf("audit fingerprint: %w", err)
	}
	digest := sha256.Sum256(canonical)
	m.ContentHash = hex.EncodeToString(digest[:])
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		if len(record.InjectedForms) == 0 {
			return nil
		}
		forms := make([]AuditInjectedForm, 0, len(record.InjectedForms))
		for position, form := range record.InjectedForms {
			forms = append(forms, AuditInjectedForm{AuditRecordID: record.ID, Position: position, ContentType: form.ContentType, Body: form.Body, Truncated: form.Truncated, Redacted: form.Redacted, OriginalBodyBytes: form.OriginalBodyBytes, FabricOriginID: form.FabricOriginID, FabricOriginAttestation: form.FabricOriginAttestation})
		}
		return tx.Create(&forms).Error
	})
	if isUniqueViolation(err) {
		var stored AuditRecord
		if loadErr := r.db.WithContext(ctx).Select("content_hash").First(&stored, "id = ?", record.ID).Error; loadErr != nil {
			return loadErr
		}
		if stored.ContentHash == m.ContentHash {
			return req.ErrAlreadyExists
		}
		if stored.ContentHash == "" {
			// Legacy debug rows predate fingerprints and retain PostgreSQL's microsecond
			// timestamp precision. New rows compare the complete original protobuf value.
			existing, loadErr := r.Get(ctx, record.ID)
			if loadErr != nil {
				return loadErr
			}
			want, got := auditcodec.ToProto(record), auditcodec.ToProto(existing)
			want.RecordedAt.Nanos = want.RecordedAt.Nanos / int32(time.Microsecond) * int32(time.Microsecond)
			got.RecordedAt.Nanos = got.RecordedAt.Nanos / int32(time.Microsecond) * int32(time.Microsecond)
			if proto.Equal(want, got) {
				return req.ErrAlreadyExists
			}
		}
		return req.ErrRecordConflict
	}
	return err
}
func (r *Repository) Get(ctx context.Context, id string) (req.Record, error) {
	if err := r.ensure(ctx); err != nil {
		return req.Record{}, err
	}
	var m AuditRecord
	err := r.db.WithContext(ctx).First(&m, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return req.Record{}, req.ErrNotFound
	}
	if err != nil {
		return req.Record{}, err
	}
	forms, err := r.injectedForms(ctx, []string{m.ID})
	if err != nil {
		return req.Record{}, err
	}
	return fromModel(m, forms[m.ID]), nil
}
func (r *Repository) List(ctx context.Context, q req.Query) (req.Page, error) {
	if err := r.ensure(ctx); err != nil {
		return req.Page{}, err
	}
	db := r.db.WithContext(ctx).Model(&AuditRecord{})
	if q.AuthorizationRecordID != "" {
		db = db.Where(`response_observation ->> 'authorization_record_id' = ? OR
 (middleware_response_observation ->> 'authorization_record_id' = ? AND EXISTS (
 SELECT 1 FROM audit_records a WHERE `+middlewareLinkSQL+`))`, q.AuthorizationRecordID, q.AuthorizationRecordID)
	}
	if q.TraceID != "" {
		db = db.Where("trace_id = ?", q.TraceID)
	}
	if q.SpanID != "" {
		db = db.Where("span_id = ?", q.SpanID)
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		pattern := "%" + strings.ToLower(search) + "%"
		// Context only: never search JSON response captures or retained bodies.
		db = db.Where("LOWER(id) LIKE ? OR LOWER(trace_id) LIKE ? OR LOWER(span_id) LIKE ? OR LOWER(mediation_item_id) LIKE ? OR LOWER(episode_urn) LIKE ? OR LOWER(mas_id) LIKE ? OR LOWER(source_agent_id) LIKE ? OR LOWER(destination_agent_id) LIKE ? OR LOWER(protocol) LIKE ? OR LOWER(route) LIKE ? OR LOWER(item_kind) LIKE ? OR LOWER(operating_model) LIKE ? OR LOWER(COALESCE(middleware_authorization -> 'context', middleware_response_observation -> 'context')::text) LIKE ?", pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern)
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
	ids := make([]string, 0, len(rows))
	for _, m := range rows {
		ids = append(ids, m.ID)
	}
	forms, err := r.injectedForms(ctx, ids)
	if err != nil {
		return req.Page{}, err
	}
	for _, m := range rows {
		p.Records = append(p.Records, fromModel(m, forms[m.ID]))
	}
	return p, nil
}

func (r *Repository) injectedForms(ctx context.Context, recordIDs []string) (map[string][]AuditInjectedForm, error) {
	formsByRecord := make(map[string][]AuditInjectedForm)
	if len(recordIDs) == 0 {
		return formsByRecord, nil
	}
	var forms []AuditInjectedForm
	if err := r.db.WithContext(ctx).Where("audit_record_id IN ?", recordIDs).Order("audit_record_id, position").Find(&forms).Error; err != nil {
		return nil, err
	}
	for _, form := range forms {
		formsByRecord[form.AuditRecordID] = append(formsByRecord[form.AuditRecordID], form)
	}
	return formsByRecord, nil
}

func isUniqueViolation(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
func (r *Repository) Filters(ctx context.Context) (req.Filters, error) {
	if err := r.ensure(ctx); err != nil {
		return req.Filters{}, err
	}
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
