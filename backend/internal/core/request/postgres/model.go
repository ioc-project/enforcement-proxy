package postgres

import (
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"time"
)

type AuditRecord struct {
	ID                         string    `gorm:"primaryKey;size:36"`
	RecordedAt                 time.Time `gorm:"index"`
	TraceID                    string    `gorm:"index"`
	MediationItemID            string
	EpisodeURN                 string
	MASID                      string
	SourceAgentID              string `gorm:"index"`
	DestinationAgentID         string `gorm:"index"`
	Protocol                   string
	Route                      string
	ItemKind                   string
	OperatingModel             string
	SubmittedContentType       string
	SubmittedBody              []byte
	SubmittedTruncated         bool
	SubmittedRedacted          bool
	SubmittedOriginalBodyBytes int64
	ReturnedDisposition        string `gorm:"index"`
	AppliedOutcome             string `gorm:"index"`
	DispositionReason          string
	DecidingCFIdentity         string
	DegradationReason          string
	UpstreamInvocation         string
}

func (AuditRecord) TableName() string { return "audit_records" }
func toModel(r req.Record) AuditRecord {
	return AuditRecord{ID: r.ID, RecordedAt: r.RecordedAt, TraceID: r.TraceID, MediationItemID: r.MediationItemID, EpisodeURN: r.EpisodeURN, MASID: r.MASID, SourceAgentID: r.SourceAgentID, DestinationAgentID: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Route, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, SubmittedContentType: r.SubmittedForm.ContentType, SubmittedBody: r.SubmittedForm.Body, SubmittedTruncated: r.SubmittedForm.Truncated, SubmittedRedacted: r.SubmittedForm.Redacted, SubmittedOriginalBodyBytes: r.SubmittedForm.OriginalBodyBytes, ReturnedDisposition: string(r.ReturnedDisposition), AppliedOutcome: string(r.AppliedOutcome), DispositionReason: r.DispositionReason, DecidingCFIdentity: r.DecidingCFIdentity, DegradationReason: r.DegradationReason, UpstreamInvocation: string(r.UpstreamInvocation)}
}
func fromModel(m AuditRecord) req.Record {
	return req.Record{ID: m.ID, RecordedAt: m.RecordedAt, TraceID: m.TraceID, MediationItemID: m.MediationItemID, EpisodeURN: m.EpisodeURN, MASID: m.MASID, SourceAgentID: m.SourceAgentID, DestinationAgentID: m.DestinationAgentID, Protocol: m.Protocol, Route: m.Route, ItemKind: m.ItemKind, OperatingModel: m.OperatingModel, SubmittedForm: req.CapturedForm{ContentType: m.SubmittedContentType, Body: m.SubmittedBody, Truncated: m.SubmittedTruncated, Redacted: m.SubmittedRedacted, OriginalBodyBytes: m.SubmittedOriginalBodyBytes}, ReturnedDisposition: req.Action(m.ReturnedDisposition), AppliedOutcome: req.Outcome(m.AppliedOutcome), DispositionReason: m.DispositionReason, DecidingCFIdentity: m.DecidingCFIdentity, DegradationReason: m.DegradationReason, UpstreamInvocation: req.UpstreamState(m.UpstreamInvocation)}
}
