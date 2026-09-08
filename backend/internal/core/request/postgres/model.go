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
	HasModifiedForm            bool
	ModifiedContentType        string
	ModifiedBody               []byte
	ModifiedTruncated          bool
	ModifiedRedacted           bool
	ModifiedOriginalBodyBytes  int64
	ReturnedDisposition        string `gorm:"index"`
	AppliedOutcome             string `gorm:"index"`
	DispositionReason          string
	DecidingCFIdentity         string
	DegradationReason          string
	UpstreamInvocation         string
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
	m := AuditRecord{ID: r.ID, RecordedAt: r.RecordedAt, TraceID: r.TraceID, MediationItemID: r.MediationItemID, EpisodeURN: r.EpisodeURN, MASID: r.MASID, SourceAgentID: r.SourceAgentID, DestinationAgentID: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Route, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, SubmittedContentType: r.SubmittedForm.ContentType, SubmittedBody: r.SubmittedForm.Body, SubmittedTruncated: r.SubmittedForm.Truncated, SubmittedRedacted: r.SubmittedForm.Redacted, SubmittedOriginalBodyBytes: r.SubmittedForm.OriginalBodyBytes, ReturnedDisposition: string(r.ReturnedDisposition), AppliedOutcome: string(r.AppliedOutcome), DispositionReason: r.DispositionReason, DecidingCFIdentity: r.DecidingCFIdentity, DegradationReason: r.DegradationReason, UpstreamInvocation: string(r.UpstreamInvocation)}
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
	r := req.Record{ID: m.ID, RecordedAt: m.RecordedAt, TraceID: m.TraceID, MediationItemID: m.MediationItemID, EpisodeURN: m.EpisodeURN, MASID: m.MASID, SourceAgentID: m.SourceAgentID, DestinationAgentID: m.DestinationAgentID, Protocol: m.Protocol, Route: m.Route, ItemKind: m.ItemKind, OperatingModel: m.OperatingModel, SubmittedForm: req.CapturedForm{ContentType: m.SubmittedContentType, Body: m.SubmittedBody, Truncated: m.SubmittedTruncated, Redacted: m.SubmittedRedacted, OriginalBodyBytes: m.SubmittedOriginalBodyBytes}, ReturnedDisposition: req.Action(m.ReturnedDisposition), AppliedOutcome: req.Outcome(m.AppliedOutcome), DispositionReason: m.DispositionReason, DecidingCFIdentity: m.DecidingCFIdentity, DegradationReason: m.DegradationReason, UpstreamInvocation: req.UpstreamState(m.UpstreamInvocation)}
	if m.HasModifiedForm {
		r.ModifiedForm = &req.CapturedForm{ContentType: m.ModifiedContentType, Body: m.ModifiedBody, Truncated: m.ModifiedTruncated, Redacted: m.ModifiedRedacted, OriginalBodyBytes: m.ModifiedOriginalBodyBytes}
	}
	for _, form := range injected {
		r.InjectedForms = append(r.InjectedForms, req.CapturedForm{ContentType: form.ContentType, Body: form.Body, Truncated: form.Truncated, Redacted: form.Redacted, OriginalBodyBytes: form.OriginalBodyBytes, FabricOriginID: form.FabricOriginID, FabricOriginAttestation: form.FabricOriginAttestation})
	}
	return r
}
