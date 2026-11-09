// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"encoding/json"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"time"
)

type AuditRecord struct {
	ContentHash                   string    `gorm:"size:64"`
	ID                            string    `gorm:"primaryKey;size:36"`
	RecordedAt                    time.Time `gorm:"index"`
	TraceID                       string    `gorm:"index;index:idx_audit_activity,priority:1"`
	SpanID                        string    `gorm:"not null;default:'';index:idx_audit_activity,priority:2"`
	MediationItemID               string
	EpisodeURN                    string
	MASID                         string
	SourceAgentID                 string `gorm:"index"`
	DestinationAgentID            string `gorm:"index"`
	Protocol                      string
	Route                         string
	ItemKind                      string
	OperatingModel                string
	Extra                         json.RawMessage `gorm:"type:jsonb;not null;default:'{}'"`
	BoundaryEvidence              json.RawMessage `gorm:"type:jsonb;not null;default:'{}'"`
	SubmittedContentType          string
	SubmittedBody                 []byte
	SubmittedTruncated            bool
	SubmittedRedacted             bool
	SubmittedOriginalBodyBytes    int64
	HasModifiedForm               bool
	ModifiedContentType           string
	ModifiedBody                  []byte
	ModifiedTruncated             bool
	ModifiedRedacted              bool
	ModifiedOriginalBodyBytes     int64
	ReturnedDisposition           string `gorm:"index"`
	AppliedOutcome                string `gorm:"index"`
	DispositionReason             string
	DecidingCFIdentity            string
	DegradationReason             string
	UpstreamInvocation            string
	Authorization                 json.RawMessage `gorm:"type:jsonb"`
	ResponseObservation           json.RawMessage `gorm:"type:jsonb;index:idx_audit_authorization_record,expression:(response_observation ->> 'authorization_record_id'),where:response_observation IS NOT NULL"`
	MiddlewareAuthorization       json.RawMessage `gorm:"type:jsonb"`
	MiddlewareResponseObservation json.RawMessage `gorm:"type:jsonb;index:idx_audit_middleware_authorization_record,expression:(middleware_response_observation ->> 'authorization_record_id'),where:middleware_response_observation IS NOT NULL"`
}

func (AuditRecord) TableName() string { return "audit_records" }

type AuditInjectedForm struct {
	AuditRecordID           string `gorm:"primaryKey;size:36"`
	Position                int    `gorm:"primaryKey"`
	ContentType             string
	Body                    []byte
	Truncated               bool
	Redacted                bool
	OriginalBodyBytes       int64
	FabricOriginID          string
	FabricOriginAttestation string
}

func (AuditInjectedForm) TableName() string { return "audit_record_injected_forms" }

func toModel(r req.Record) AuditRecord {
	m := AuditRecord{ID: r.ID, RecordedAt: r.RecordedAt, TraceID: r.TraceID, SpanID: r.SpanID, MediationItemID: r.MediationItemID, EpisodeURN: r.EpisodeURN, MASID: r.MASID, SourceAgentID: r.SourceAgentID, DestinationAgentID: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Route, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, Extra: marshalExtra(r.Extra), SubmittedContentType: r.SubmittedForm.ContentType, SubmittedBody: r.SubmittedForm.Body, SubmittedTruncated: r.SubmittedForm.Truncated, SubmittedRedacted: r.SubmittedForm.Redacted, SubmittedOriginalBodyBytes: r.SubmittedForm.OriginalBodyBytes, ReturnedDisposition: string(r.ReturnedDisposition), AppliedOutcome: string(r.AppliedOutcome), DispositionReason: r.DispositionReason, DecidingCFIdentity: r.DecidingCFIdentity, DegradationReason: r.DegradationReason, UpstreamInvocation: string(r.UpstreamInvocation)}
	m.BoundaryEvidence = marshalExtra(r.BoundaryEvidence)
	if r.Authorization != nil {
		m.Authorization, _ = json.Marshal(r.Authorization)
	}
	if r.ResponseObservation != nil {
		m.ResponseObservation, _ = json.Marshal(r.ResponseObservation)
	}
	if r.MiddlewareAuthorization != nil {
		m.MiddlewareAuthorization, _ = json.Marshal(r.MiddlewareAuthorization)
	}
	if r.MiddlewareResponseObservation != nil {
		m.MiddlewareResponseObservation, _ = json.Marshal(r.MiddlewareResponseObservation)
	}
	if r.ModifiedForm != nil {
		m.HasModifiedForm = true
		m.ModifiedContentType = r.ModifiedForm.ContentType
		m.ModifiedBody = r.ModifiedForm.Body
		m.ModifiedTruncated = r.ModifiedForm.Truncated
		m.ModifiedRedacted = r.ModifiedForm.Redacted
		m.ModifiedOriginalBodyBytes = r.ModifiedForm.OriginalBodyBytes
	}
	return m
}
func fromModel(m AuditRecord, injected []AuditInjectedForm) req.Record {
	r := req.Record{ID: m.ID, RecordedAt: m.RecordedAt, TraceID: m.TraceID, SpanID: m.SpanID, MediationItemID: m.MediationItemID, EpisodeURN: m.EpisodeURN, MASID: m.MASID, SourceAgentID: m.SourceAgentID, DestinationAgentID: m.DestinationAgentID, Protocol: m.Protocol, Route: m.Route, ItemKind: m.ItemKind, OperatingModel: m.OperatingModel, Extra: unmarshalExtra(m.Extra), SubmittedForm: req.CapturedForm{ContentType: m.SubmittedContentType, Body: m.SubmittedBody, Truncated: m.SubmittedTruncated, Redacted: m.SubmittedRedacted, OriginalBodyBytes: m.SubmittedOriginalBodyBytes}, ReturnedDisposition: req.Action(m.ReturnedDisposition), AppliedOutcome: req.Outcome(m.AppliedOutcome), DispositionReason: m.DispositionReason, DecidingCFIdentity: m.DecidingCFIdentity, DegradationReason: m.DegradationReason, UpstreamInvocation: req.UpstreamState(m.UpstreamInvocation)}
	r.BoundaryEvidence = unmarshalExtra(m.BoundaryEvidence)
	if len(m.Authorization) != 0 {
		_ = json.Unmarshal(m.Authorization, &r.Authorization)
	}
	if len(m.ResponseObservation) != 0 {
		_ = json.Unmarshal(m.ResponseObservation, &r.ResponseObservation)
	}
	if len(m.MiddlewareAuthorization) != 0 {
		_ = json.Unmarshal(m.MiddlewareAuthorization, &r.MiddlewareAuthorization)
	}
	if len(m.MiddlewareResponseObservation) != 0 {
		_ = json.Unmarshal(m.MiddlewareResponseObservation, &r.MiddlewareResponseObservation)
	}
	if m.HasModifiedForm {
		r.ModifiedForm = &req.CapturedForm{ContentType: m.ModifiedContentType, Body: m.ModifiedBody, Truncated: m.ModifiedTruncated, Redacted: m.ModifiedRedacted, OriginalBodyBytes: m.ModifiedOriginalBodyBytes}
	}
	for _, form := range injected {
		r.InjectedForms = append(r.InjectedForms, req.CapturedForm{ContentType: form.ContentType, Body: form.Body, Truncated: form.Truncated, Redacted: form.Redacted, OriginalBodyBytes: form.OriginalBodyBytes, FabricOriginID: form.FabricOriginID, FabricOriginAttestation: form.FabricOriginAttestation})
	}
	return r
}

func marshalExtra(extra map[string]string) json.RawMessage {
	if len(extra) == 0 {
		return json.RawMessage(`{}`)
	}
	encoded, err := json.Marshal(extra)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return encoded
}

func unmarshalExtra(encoded json.RawMessage) map[string]string {
	extra := make(map[string]string)
	if len(encoded) == 0 {
		return extra
	}
	if err := json.Unmarshal(encoded, &extra); err != nil || extra == nil {
		return make(map[string]string)
	}
	return extra
}
