// Package request holds the transport-neutral audit record domain model.
package request

import "time"

type Action string

// ActionModify and ActionInject remain explicit so a future CF enum expansion
// cannot be silently treated as allow or block. Modify requires a versioned
// replacement body or patch; inject requires messages, ordering/causality and
// fabric-origin attribution. The proxy never infers or invents those fields.
const (
	ActionUnspecified Action = "unspecified"
	ActionAllow       Action = "allow"
	ActionBlock       Action = "block"
	ActionModify      Action = "modify"
	ActionInject      Action = "inject"
)

type Outcome string

const (
	OutcomeUnspecified Outcome = "unspecified"
	OutcomeAllowed     Outcome = "allowed"
	OutcomeBlocked     Outcome = "blocked"
	OutcomeDegraded    Outcome = "degraded"
	OutcomeUnsupported Outcome = "unsupported"
)

type UpstreamState string

const (
	UpstreamUnspecified UpstreamState = "unspecified"
	UpstreamNotCalled   UpstreamState = "not_called"
	UpstreamAttempted   UpstreamState = "attempted"
	UpstreamCompleted   UpstreamState = "completed"
)

type AuthorizationContext struct {
	EvaluationID string `json:"evaluation_id"`
	MessageID    string `json:"message_id"`
	SendTraceID  string `json:"send_trace_id"`
	SendSpanID   string `json:"send_span_id"`
	LatencyMs    int64  `json:"latency_ms"`
}

type ResponseObservation struct {
	AuthorizationRecordID string               `json:"authorization_record_id"`
	Authorization         AuthorizationContext `json:"authorization"`
	StartedAt             time.Time            `json:"started_at"`
	CompletedAt           time.Time            `json:"completed_at"`
	ResponseForm          *CapturedForm        `json:"response_form,omitempty"`
	ErrorCode             string               `json:"error_code,omitempty"`
	LatencyMs             int64                `json:"latency_ms"`
}

type CapturedForm struct {
	ContentType             string
	Body                    []byte
	Truncated               bool
	Redacted                bool
	OriginalBodyBytes       int64
	FabricOriginID          string
	FabricOriginAttestation string
}
type Record struct {
	ID                 string
	RecordedAt         time.Time
	TraceID            string
	SpanID             string
	MediationItemID    string
	EpisodeURN         string
	MASID              string
	SourceAgentID      string
	DestinationAgentID string
	Protocol           string
	Route              string
	ItemKind           string
	OperatingModel     string
	// Extra is the normalized enforcement metadata prepared for CF submission,
	// retained as proxy-local evidence even when local validation rejects it.
	Extra map[string]string
	// BoundaryEvidence is proxy-local publication evidence, never sent in CF extra.
	BoundaryEvidence    map[string]string
	SubmittedForm       CapturedForm
	ModifiedForm        *CapturedForm
	InjectedForms       []CapturedForm
	ReturnedDisposition Action
	AppliedOutcome      Outcome
	DispositionReason   string
	DecidingCFIdentity  string
	DegradationReason   string
	UpstreamInvocation  UpstreamState
	Authorization       *AuthorizationContext
	ResponseObservation *ResponseObservation
}
type Query struct {
	AuthorizationRecordID                              string
	TraceID, SpanID, SourceAgentID, DestinationAgentID string
	Search                                             string
	Disposition                                        Action
	Outcome                                            Outcome
	PageSize                                           int
	Offset                                             int
}
type Page struct {
	Records    []Record
	NextOffset int
	Total      int64
}
type FilterOption struct {
	Value string
	Count int64
}
type Filters struct{ SourceAgents, DestinationAgents, Dispositions, Outcomes []FilterOption }

// Metrics summarize persisted audit records in a bounded time window.
type MetricCount struct {
	Value string
	Count int64
}

type MetricBucket struct {
	Start time.Time
	Count int64
}

type Metrics struct {
	ObservedRecords     int64
	Outcomes            []MetricCount
	Dispositions        []MetricCount
	UpstreamInvocations []MetricCount
	Protocols           []MetricCount
	Timeline            []MetricBucket
}
