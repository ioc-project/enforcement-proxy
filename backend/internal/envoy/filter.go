// The HTTP filter adapts transport-neutral mediation to an Envoy-like HTTP
// callback model. The concrete Envoy ABI lives in cmd/ioc-sidecar-core.
package envoy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type Status int

const (
	Continue Status = iota
	StopAndBuffer
	StopAndBufferWatermark
	Running
)

type HeaderMap interface {
	Get(string) string
	Set(string, string)
	Del(string)
}

type Callbacks interface {
	Continue()
	SendLocalReply(status int, body string)
	PeerInfo() PeerInfo
}

// ActivationGate validates local controller state before evaluation and release.
// It is independent of the CF failure posture and shared across filter streams.
type ActivationGate interface {
	Check() error
}

type Config struct {
	ActiveSpanBridge bool
	Routes           RouteTable
	Mediation        mediation.Service
	MaxBodyBytes     int
	DecisionTimeout  time.Duration
	Boundary         *mediation.Boundary
	ActivationGate   ActivationGate
}

type HTTPFilter struct {
	cfg             Config
	callbacks       Callbacks
	mediationCtx    context.Context
	cancelMediation context.CancelFunc
	headers         HeaderMap
	metadata        mediation.Metadata
	route           Route
	configured      bool
	deadlineError   error
	traceID         string
	spanID          string
	contentType     string
	body            []byte
	bodyBytes       int64
	bodyTruncated   bool
	decision        mediation.Decision
	decisionMu      sync.Mutex
	callbackMu      sync.Mutex
	started         bool
	decisionReady   bool
	continued       bool
	localReply      bool
	streamEnded     bool
	completed       bool
	transportParent string
	snapshot        activity.Snapshot
	releaseSnapshot func()
	releaseOnce     sync.Once
}

func NewHTTPFilter(cfg Config, callbacks Callbacks) *HTTPFilter {
	mediationCtx, cancelMediation := context.WithCancel(context.Background())
	return &HTTPFilter{cfg: cfg, callbacks: callbacks, mediationCtx: mediationCtx, cancelMediation: cancelMediation}
}

func (f *HTTPFilter) DecodeHeaders(headers HeaderMap, endStream bool) Status {
	f.headers = headers
	activeTrace, activeSpan, activeValid := activeSpanReference(headers)
	route, configured := f.cfg.Routes.Match(headers.Get(":path"))
	if f.cfg.Routes.HasClusterVariants(headers.Get(":path")) {
		route, configured = f.cfg.Routes.Match(headers.Get(":path"), f.callbacks.PeerInfo().UpstreamCluster)
	}
	if f.cfg.Routes.Direction == "inbound" {
		route, configured = f.cfg.Routes.MatchPeer(headers.Get(":path"), f.callbacks.PeerInfo())
	}
	if !configured {
		return Continue
	}
	metadata := route.metadata()
	if len(route.JSONRPCMethods) > 0 && headers.Get(":method") != "POST" {
		return Continue
	}
	f.configured = true
	f.metadata = metadata
	f.route = route
	budget := f.cfg.DecisionTimeout
	if budget <= 0 {
		budget = 2 * time.Second
	}
	deadline := time.Now().Add(budget)
	carrier := headers.Get("x-ioc-decision-deadline-ms")
	present := carrier != ""
	if values, ok := headers.(interface{ Values(string) []string }); ok {
		carriers := values.Values("x-ioc-decision-deadline-ms")
		present = len(carriers) > 0
		if len(carriers) > 1 {
			f.deadlineError = errors.New("multiple decision deadlines")
		}
	}
	if present {
		ms, err := strconv.ParseInt(carrier, 10, 64)
		if err != nil || ms <= 0 || strconv.FormatInt(ms, 10) != carrier {
			f.deadlineError = errors.New("invalid decision deadline")
		} else if proposed := time.UnixMilli(ms); !proposed.After(time.Now()) {
			f.deadlineError = errors.New("expired decision deadline")
		} else if proposed.Before(deadline) {
			deadline = proposed
		}
	}
	f.mediationCtx, f.cancelMediation = context.WithDeadline(f.mediationCtx, deadline)
	parent := headers.Get("traceparent")
	parentPresent, parentSingleton := parent != "", true
	if values, ok := headers.(interface{ Values(string) []string }); ok {
		parents := values.Values("traceparent")
		parentPresent, parentSingleton = len(parents) > 0, len(parents) == 1
	}
	f.transportParent = parent
	if !parentPresent && f.cfg.ActiveSpanBridge {
		if activeValid {
			f.traceID, f.spanID = activeTrace, activeSpan
		}
	} else if parent == "" && f.route.ActivityContext == "" && !f.cfg.ActiveSpanBridge {
		f.traceID = ensureTraceparent(headers)
		f.spanID = strings.Split(headers.Get("traceparent"), "-")[2]
	} else if traceID, valid := validTraceparent(parent); valid && (!f.cfg.ActiveSpanBridge || parentSingleton) {
		f.traceID = traceID
		f.spanID = strings.Split(parent, "-")[2]
	}
	if parent == "" {
		f.transportParent = headers.Get("traceparent")
	}
	f.contentType = headers.Get("content-type")
	if f.route.ActivityProfile == "boundary" {
		if f.cfg.Boundary == nil || f.cfg.MaxBodyBytes <= 0 {
			return f.rejectAdmission(503, "boundary profile is not configured")
		}
		if (parent != "" || f.cfg.ActiveSpanBridge) && f.traceID == "" {
			return f.rejectAdmission(400, "invalid transport context")
		}
		mediaType, _, err := mime.ParseMediaType(f.contentType)
		if err != nil || (mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json")) || headers.Get("upgrade") != "" {
			return f.rejectAdmission(415, "unsupported boundary input profile")
		}
		release, ok := f.cfg.Boundary.Acquire()
		if !ok {
			return f.rejectAdmission(503, "snapshot capacity exhausted")
		}
		f.releaseSnapshot = release
		deadline, _ := f.mediationCtx.Deadline()
		if holdDeadline := time.Now().Add(f.cfg.Boundary.HoldBudget); holdDeadline.Before(deadline) {
			deadline = holdDeadline
		}
		f.cancelMediation()
		f.mediationCtx, f.cancelMediation = context.WithDeadline(context.Background(), deadline)
		// Headers are captured before starting the acquisition deadline. Native
		// callbacks are serialized against teardown by callbackMu.
		if !parentPresent && f.cfg.ActiveSpanBridge && activeValid {
			f.mediationCtx = activity.WithParentReference(f.mediationCtx, activity.Reference{TraceID: activeTrace, SpanID: activeSpan})
		}
		f.snapshot = activity.Snapshot{MASID: f.metadata.MASID, Source: f.metadata.SourceAgentID, Destination: f.metadata.DestinationAgentID, Method: headers.Get(":method"), Path: headers.Get(":path"), Authority: headers.Get(":authority"), Cluster: f.route.UpstreamCluster, ContentType: f.contentType}
		ctx := f.mediationCtx
		go func() {
			<-ctx.Done()
			if ctx.Err() == context.DeadlineExceeded {
				f.rejectAdmission(408, "boundary input acquisition timed out")
			}
		}()
	}
	deadlineState := "default"
	if present {
		deadlineState = "received"
	}
	if f.deadlineError != nil {
		deadlineState = "invalid"
	}
	deadline, _ = f.mediationCtx.Deadline()
	slog.InfoContext(f.mediationCtx, "Mediated HTTP headers received", "stage", "headers.received", "adapter", "envoy", "route", f.route.Path, "protocol", metadata.Protocol, "mas_id", metadata.MASID, "source_agent_id", metadata.SourceAgentID, "destination_agent_id", metadata.DestinationAgentID, "identity_source", "configured_route", "activity_context", f.route.ActivityContext, "http_trace_id", f.traceID, "http_span_id", f.spanID, "traceparent_present", parentPresent, "traceparent_generated", parent == "" && f.route.ActivityContext == "" && !f.cfg.ActiveSpanBridge, "active_span_bridge", !parentPresent && f.cfg.ActiveSpanBridge && activeValid, "content_type", f.contentType, "decision_deadline_source", deadlineState, "decision_deadline", deadline)
	if endStream {
		return f.startMediation()
	}
	return StopAndBufferWatermark
}

func (f *HTTPFilter) DecodeData(body []byte, endStream bool) Status {
	if !f.configured {
		return Continue
	}
	f.bodyBytes += int64(len(body))
	remaining := f.cfg.MaxBodyBytes - len(f.body)
	if remaining > 0 {
		if remaining > len(body) {
			remaining = len(body)
		}
		f.body = append(f.body, body[:remaining]...)
	}
	if remaining < len(body) {
		f.bodyTruncated = true
		if f.route.ActivityProfile == "boundary" || len(f.route.JSONRPCMethods) > 0 {
			return f.rejectAdmission(413, "boundary input exceeds complete snapshot limit")
		}
	}
	if !endStream {
		return StopAndBufferWatermark
	}
	return f.startMediation()
}

// DecodeTrailers completes a buffered request that has no final data frame.
// Envoy delivers this callback instead of DecodeData(..., true) for requests
// whose body is followed by trailers.
func (f *HTTPFilter) DecodeTrailers() Status {
	if !f.configured {
		return Continue
	}
	if f.route.ActivityProfile == "boundary" {
		return f.rejectAdmission(415, "trailers are outside the boundary input profile")
	}
	return f.startMediation()
}

func (f *HTTPFilter) startMediation() Status {
	if len(f.route.JSONRPCMethods) > 0 {
		// JSON-RPC member names are case-sensitive. Struct decoding folds
		// keys such as METHOD, unlike the application's exact-key dispatch.
		var rpc map[string]json.RawMessage
		var selectedMethod string
		if json.Unmarshal(f.body, &rpc) != nil || json.Unmarshal(rpc["method"], &selectedMethod) != nil || selectedMethod == "" {
			return f.rejectAdmission(400, "invalid JSON-RPC envelope")
		}
		selected := false
		for _, method := range f.route.JSONRPCMethods {
			if method == selectedMethod {
				selected = true
			}
		}
		if !selected {
			f.callbackMu.Lock()
			defer f.callbackMu.Unlock()
			f.decisionMu.Lock()
			if f.started {
				f.decisionMu.Unlock()
				return Running
			}
			f.started, f.configured = true, false
			f.decisionMu.Unlock()
			f.cancelMediation()
			f.releaseOnce.Do(func() {
				if f.releaseSnapshot != nil {
					f.releaseSnapshot()
				}
			})
			return Continue
		}
	}
	if f.route.ActivityProfile == "boundary" {
		if !json.Valid(f.body) || hasActivityCarrier(f.body) {
			return f.rejectAdmission(400, "invalid JSON or conflicting application activity")
		}
		f.snapshot.Body = append([]byte(nil), f.body...)
	}
	if f.start() {
		go f.mediate()
	}
	return Running
}

func (f *HTTPFilter) start() bool {
	f.decisionMu.Lock()
	defer f.decisionMu.Unlock()
	if f.started {
		return false
	}
	f.started = true
	return true
}

func (f *HTTPFilter) EncodeHeaders(endStream bool) Status {
	return Continue
}

func (f *HTTPFilter) EncodeData(endStream bool) Status {
	return Continue
}

// EncodeTrailers completes an upstream response that ends in trailers rather
// than a final data frame.
func (f *HTTPFilter) EncodeTrailers() Status {
	return Continue
}

// CompleteUpstreamResponse records a completed upstream invocation after the
// transport adapter has confirmed that the terminal response came from an
// upstream peer. Generic encode callbacks are insufficient: Envoy invokes them
// for router-generated local errors too.
func (f *HTTPFilter) CompleteUpstreamResponse() {
	f.completeUpstream()
}

// completeUpstream is called only after a transport adapter confirms an
// upstream response. callbacks.Continue() can happen only after mediate() has
// written f.decision. The decisionMu lock guards the field access.
func (f *HTTPFilter) completeUpstream() {
	f.decisionMu.Lock()
	if f.completed || !f.decision.Allow {
		f.decisionMu.Unlock()
		return
	}
	f.completed = true
	decision := f.decision
	f.decisionMu.Unlock()
	if err := f.cfg.Mediation.CompleteUpstream(context.Background(), decision.Record); err != nil {
		slog.Error("sidecar audit completion failed", "audit_record_id", decision.Record.ID, "trace_id", decision.Record.TraceID, "span_id", f.spanID, "error", err)
	}
}

func (f *HTTPFilter) mediate() {
	var referenceErr error
	metadata := f.metadata
	var activity observeActivity
	if f.route.ActivityContext == "a2a_observe" {
		activity, referenceErr = a2aActivity(f.body, f.bodyTruncated)
	} else if f.route.ActivityContext == "mcp_observe" {
		activity, referenceErr = mcpActivity(f.body, f.bodyTruncated, f.traceID, f.spanID)
	}
	if referenceErr == nil && activity.TraceID != "" {
		f.traceID, f.spanID = activity.TraceID, activity.SpanID
		metadata.Extra = activity.extra()
	}
	level := slog.LevelInfo
	if referenceErr != nil {
		level = slog.LevelWarn
	}
	source := contextSource(f.route.ActivityContext, f.body, referenceErr)
	if f.cfg.ActiveSpanBridge && f.transportParent == "" && f.traceID != "" && (f.route.ActivityContext == "" || f.route.ActivityContext == "http") {
		source = "envoy.active_span"
	}
	slog.Log(f.mediationCtx, level, "Enforcement activity context resolved", "stage", "context.resolved", "adapter", "envoy", "route", f.route.Path, "protocol", metadata.Protocol, "mas_id", metadata.MASID, "source_agent_id", metadata.SourceAgentID, "destination_agent_id", metadata.DestinationAgentID, "trace_id", f.traceID, "span_id", f.spanID, "context_source", source, "valid", referenceErr == nil && f.traceID != "" && f.spanID != "", "body_truncated", f.bodyTruncated)
	in := mediation.Input{Metadata: metadata, TraceID: f.traceID, SpanID: f.spanID, ContentType: f.contentType, Body: f.body, BodyTruncated: f.bodyTruncated, OriginalBodyBytes: f.bodyBytes}
	if f.route.ActivityProfile == "boundary" {
		in.SpanID = ""
	}
	// Serialize access to Envoy-owned state with teardown, just like terminal
	// callbacks. Do not hold this lock while waiting for CF.
	f.callbackMu.Lock()
	f.decisionMu.Lock()
	ended := f.streamEnded
	f.decisionMu.Unlock()
	if ended {
		f.callbackMu.Unlock()
		return
	}
	peer := f.callbacks.PeerInfo()
	peerErr := f.route.ValidatePeer(peer)
	admission, activationErr := runtimegate.Begin(f.cfg.ActivationGate)
	f.callbackMu.Unlock()
	var decision mediation.Decision
	var err error
	if referenceErr != nil {
		decision, err = f.cfg.Mediation.Reject(in, referenceErr)
	} else if f.deadlineError != nil {
		decision, err = f.cfg.Mediation.Reject(in, f.deadlineError)
	} else if f.mediationCtx.Err() != nil {
		decision, err = f.cfg.Mediation.Reject(in, f.mediationCtx.Err())
	} else if activationErr != nil {
		decision, err = f.cfg.Mediation.Reject(in, activationErr)
	} else if peerErr != nil {
		slog.Warn("Envoy peer binding rejected", "stage", "peer.rejected", "cause", peerErr, "certificate_validated", peer.CertificateValidated, "uri_san_count", len(peer.URISANs), "upstream_cluster", peer.UpstreamCluster)
		decision, err = f.cfg.Mediation.Reject(in, peerErr)
	} else {
		if f.route.ActivityProfile == "boundary" {
			decision, err = f.cfg.Boundary.Mediate(f.mediationCtx, f.cfg.Mediation, in, f.snapshot, f.transportParent)
		} else {
			decision, err = f.cfg.Mediation.Mediate(f.mediationCtx, in)
		}
	}
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.decisionMu.Lock()
	f.decision = decision
	f.decisionReady = true
	if f.streamEnded {
		if decision.Allow {
			decision.Allow = false
			decision.Record.AppliedOutcome = req.OutcomeDegraded
			decision.Record.DegradationReason = "canceled_before_upstream"
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
			f.decision = decision
		}
		f.completed = true
		f.decisionMu.Unlock()
		logApplication(decision.Record, "canceled", 0)
		f.recordFinal(decision.Record)
		return
	}
	f.decisionMu.Unlock()
	// Recheck before forwarding: CF may have taken time and a changed route
	// must never reuse a disposition for another destination.
	if decision.Allow {
		peerErr := f.route.ValidatePeer(f.callbacks.PeerInfo())
		if peerErr == nil && f.route.ActivityProfile == "boundary" && (f.headers.Get(":path") != f.snapshot.Path || f.headers.Get(":method") != f.snapshot.Method || f.headers.Get(":authority") != f.snapshot.Authority || f.headers.Get("content-type") != f.snapshot.ContentType) {
			peerErr = errors.New("forwarding snapshot changed")
		}
		if activationErr := admission.Check(f.cfg.ActivationGate); peerErr != nil || activationErr != nil || f.mediationCtx.Err() != nil {
			slog.Warn("Enforcement release validation rejected", "stage", "enforcement.release_rejected", "adapter", "envoy", "trace_id", decision.Record.TraceID, "span_id", decision.Record.SpanID, "peer_binding_valid", peerErr == nil, "activation_valid", activationErr == nil, "decision_context_valid", f.mediationCtx.Err() == nil)
			decision.Allow = false
			decision.Record.AppliedOutcome = req.OutcomeDegraded
			decision.Record.DegradationReason = "local_validation"
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
			err = mediation.ErrInvalidInput
			f.decisionMu.Lock()
			f.decision = decision
			f.decisionMu.Unlock()
		}
	}
	if err != nil {
		if errors.Is(err, mediation.ErrInvalidInput) {
			f.markLocalReply()
			f.reply(decision, 403, "blocked: invalid enforcement input or peer binding\n")
			return
		}
		if errors.Is(err, mediation.ErrUnsupportedDisposition) {
			f.markLocalReply()
			f.reply(decision, 502, "unsupported enforcement disposition\n")
			return
		}
		if decision.Record.AppliedOutcome == req.OutcomeDegraded && strings.HasPrefix(decision.Record.DegradationReason, "posture=fail_closed ") {
			f.markLocalReply()
			f.reply(decision, 403, "blocked: enforcement unavailable\n")
			return
		}
		f.markLocalReply()
		f.reply(decision, 503, "enforcement unavailable\n")
		return
	}
	if !decision.Allow {
		f.markLocalReply()
		f.reply(decision, 403, "blocked by enforcement\n")
		return
	}
	if removable, ok := f.headers.(interface{ Del(string) }); ok {
		removable.Del("x-ioc-decision-deadline-ms")
	}
	f.markContinued()
	f.callbacks.Continue()
	logApplication(decision.Record, "continue", 0)
}

func (f *HTTPFilter) reply(decision mediation.Decision, status int, body string) {
	f.callbacks.SendLocalReply(status, body)
	logApplication(decision.Record, "local_reply", status)
}

func (f *HTTPFilter) markLocalReply() {
	f.decisionMu.Lock()
	f.localReply = true
	f.decisionMu.Unlock()
}

func (f *HTTPFilter) markContinued() {
	f.decisionMu.Lock()
	f.continued = true
	f.decisionMu.Unlock()
}

// OnStreamComplete records a disposition only after Envoy has completed the
// stream. It also stops mediation which has not reached a terminal callback.
func (f *HTTPFilter) OnStreamComplete() {
	f.finishStream()
}

// OnDestroy may be called without a preceding completion callback. It shares
// the same cancellation and final-record semantics as OnStreamComplete.
func (f *HTTPFilter) OnDestroy() {
	f.finishStream()
}

func (f *HTTPFilter) finishStream() {
	// Serialize terminal Envoy callbacks against stream teardown. A terminal
	// callback must never run after Envoy begins destroying this filter.
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.cancelMediation()
	f.releaseOnce.Do(func() {
		if f.releaseSnapshot != nil {
			f.releaseSnapshot()
		}
	})
	if !f.configured {
		return
	}
	f.decisionMu.Lock()
	f.streamEnded = true
	if f.completed || !f.decisionReady || (!f.continued && !f.localReply) {
		f.decisionMu.Unlock()
		return
	}
	f.completed = true
	decision := f.decision
	f.decisionMu.Unlock()
	f.recordFinal(decision.Record)
}

// rejectAdmission can be called by the decoder or the bounded receive timer.
// It never runs CF, publishes partial evidence, or applies availability fail-open.
func (f *HTTPFilter) rejectAdmission(code int, message string) Status {
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.decisionMu.Lock()
	if f.streamEnded || f.started {
		f.decisionMu.Unlock()
		return Running
	}
	f.started = true
	auditTraceID := f.traceID
	if auditTraceID == "" {
		auditTraceID = randomHex(16)
	}
	// Correlate the local rejection without rewriting invalid caller context
	// or inventing a protected activity span that was never published.
	in := mediation.Input{Metadata: f.metadata, TraceID: auditTraceID, SpanID: "", ContentType: f.contentType}
	f.decision, _ = f.cfg.Mediation.Reject(in, errors.New(message))
	f.decision.Record.DegradationReason = "stage=snapshot trigger=admission_failure"
	f.decisionReady = true
	f.localReply = true
	f.decisionMu.Unlock()
	f.callbacks.SendLocalReply(code, message+"\n")
	return Running
}

func hasActivityCarrier(body []byte) bool {
	var value map[string]any
	if json.Unmarshal(body, &value) != nil {
		return false
	}
	lookup := func(root any, keys ...string) bool {
		for _, key := range keys {
			m, ok := root.(map[string]any)
			if !ok {
				return false
			}
			var present bool
			root, present = m[key]
			if !present {
				return false
			}
		}
		return true
	}
	if lookup(value, "metadata", "observe", "traceparent") || lookup(value, "params", "_meta", "traceparent") {
		return true
	}
	for _, shape := range a2aActivityShapes {
		if lookup(value, pathWith(shape.carrier, "traceparent")...) {
			return true
		}
	}
	return false
}

func (f *HTTPFilter) recordFinal(record req.Record) {
	if err := f.cfg.Mediation.RecordFinal(context.Background(), record); err != nil {
		slog.Error("sidecar audit final record failed", "audit_record_id", record.ID, "trace_id", record.TraceID, "span_id", f.spanID, "error", err)
	}
}

func ensureTraceparent(headers HeaderMap) string {
	if traceID, ok := validTraceparent(headers.Get("traceparent")); ok {
		return traceID
	}
	traceID := randomHex(16)
	headers.Set("traceparent", "00-"+traceID+"-"+randomHex(8)+"-01")
	return traceID
}

func validTraceparent(value string) (string, bool) {
	parts := strings.Split(value, "-")
	if len(parts) != 4 || len(parts[0]) != 2 || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 || strings.EqualFold(parts[0], "ff") {
		return "", false
	}
	if _, err := hex.DecodeString(parts[0] + parts[1] + parts[2] + parts[3]); err != nil || strings.Trim(parts[1], "0") == "" || strings.Trim(parts[2], "0") == "" {
		return "", false
	}
	return parts[1], true
}

func randomHex(size int) string {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic("filter: random trace generation failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}
