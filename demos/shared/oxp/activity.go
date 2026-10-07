// Package oxp instruments proposed demo activities through the existing OTLP
// collector and reads their context through the existing OXP REST API.
package oxp

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Reference struct{ TraceID, SpanID, MASID, Source, Destination string }
type Activity struct {
	Reference
	Text    string
	Message json.RawMessage
}
type Client struct {
	APIURL, OTLPURL string
	HTTP            *http.Client
}

// LookupErrorKind separates retryable OXP availability from activity evidence
// that is absent, invalid, or unsafe to interpret.
type LookupErrorKind string

const (
	LookupInvalidReference LookupErrorKind = "invalid_reference"
	LookupMissing          LookupErrorKind = "missing"
	LookupAmbiguous        LookupErrorKind = "ambiguous"
	LookupScopeMismatch    LookupErrorKind = "scope_mismatch"
	LookupUnavailable      LookupErrorKind = "unavailable"
	LookupPermanent        LookupErrorKind = "permanent"
)

type LookupError struct {
	Kind LookupErrorKind
	Err  error
}

func (e *LookupError) Error() string { return e.Err.Error() }
func (e *LookupError) Unwrap() error { return e.Err }

func ErrorKind(err error) LookupErrorKind {
	var lookupError *LookupError
	if errors.As(err, &lookupError) {
		return lookupError.Kind
	}
	return LookupPermanent
}

// ParseTraceparent validates an application-supplied activity carrier.
func ParseTraceparent(carrier string) (Reference, error) {
	parts := strings.Split(carrier, "-")
	if len(parts) != 4 || parts[0] != "00" || len(parts[3]) != 2 {
		return Reference{}, fmt.Errorf("invalid activity traceparent")
	}
	if _, err := hex.DecodeString(parts[3]); err != nil {
		return Reference{}, err
	}
	ref := Reference{TraceID: parts[1], SpanID: parts[2]}
	if !validID(ref.TraceID, 32) || !validID(ref.SpanID, 16) {
		return Reference{}, fmt.Errorf("invalid activity traceparent")
	}
	return ref, nil
}

func (c Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: time.Second}
}
func validID(id string, size int) bool {
	_, err := hex.DecodeString(id)
	return len(id) == size && err == nil && id == strings.ToLower(id) && id != strings.Repeat("0", size)
}
func (r Reference) validate() error {
	if !validID(r.TraceID, 32) || !validID(r.SpanID, 16) || r.MASID == "" || r.Source == "" || r.Destination == "" {
		return fmt.Errorf("invalid activity reference")
	}
	return nil
}

// WaitVisible observes read visibility, not just collector acknowledgement.
// The span-details route raises 404 for absent spans, avoiding cached empty
// session lists. Final scope/pair checking still occurs in the CE's Lookup.
func (c Client) WaitVisible(ctx context.Context, spanID string) error {
	if !validID(spanID, 16) {
		return fmt.Errorf("invalid span ID")
	}
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.APIURL, "/")+"/api/v1/spans/"+spanID, nil)
		if err != nil {
			return err
		}
		response, err := c.httpClient().Do(request)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			response.Body.Close()
			if response.StatusCode == 200 {
				return nil
			}
			if response.StatusCode != 404 {
				return fmt.Errorf("OXP readiness status %d", response.StatusCode)
			}
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Lookup uses the demo's explicit session.id=trace ID association. The current
// API omits the DB TraceId column; demo.trace_id is a publisher attribute, not
// an independently authenticated OXP trace binding. Verify raw DB IDs in E2E.
func (c Client) Lookup(ctx context.Context, r Reference) (Activity, error) {
	if err := r.validate(); err != nil {
		return Activity{}, &LookupError{Kind: LookupInvalidReference, Err: err}
	}
	endpoint := strings.TrimRight(c.APIURL, "/") + "/api/v1/sessions/" + url.PathEscape(r.TraceID) + "/spans?limit=500"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Activity{}, err
	}
	// Ask intermediaries to revalidate. OXP's current Redis response cache does
	// not honor this header; demo overlays must keep CACHE_ENABLED=false so
	// retries can observe newly published activities.
	request.Header.Set("Cache-Control", "no-cache")
	response, err := c.httpClient().Do(request)
	if err != nil {
		return Activity{}, &LookupError{Kind: LookupUnavailable, Err: err}
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		kind := LookupPermanent
		if response.StatusCode == http.StatusNotFound {
			kind = LookupMissing
		} else if response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			kind = LookupUnavailable
		}
		return Activity{}, &LookupError{Kind: kind, Err: fmt.Errorf("OXP context status %d", response.StatusCode)}
	}
	var result struct {
		Spans []struct {
			SpanID     string            `json:"span_id"`
			SessionID  string            `json:"session_id"`
			Attributes map[string]string `json:"span_attributes"`
		}
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&result); err != nil {
		return Activity{}, err
	}
	var matches []Activity
	for _, span := range result.Spans {
		if span.SpanID != r.SpanID {
			continue
		}
		attrs := span.Attributes
		if span.SessionID != r.TraceID || attrs["demo.trace_id"] != r.TraceID || attrs["demo.mas_id"] != r.MASID || attrs["demo.source_agent_id"] != r.Source || attrs["demo.destination_agent_id"] != r.Destination || attrs["demo.activity.phase"] != "proposed" {
			return Activity{}, &LookupError{Kind: LookupScopeMismatch, Err: fmt.Errorf("OXP activity scope mismatch")}
		}
		matches = append(matches, Activity{Reference: r, Text: attrs["demo.activity.text"], Message: json.RawMessage(attrs["demo.activity.message"])})
	}
	if len(matches) != 1 || matches[0].Text == "" || !json.Valid(matches[0].Message) {
		kind := LookupAmbiguous
		if len(matches) == 0 {
			kind = LookupMissing
		}
		return Activity{}, &LookupError{Kind: kind, Err: fmt.Errorf("OXP activity %s or incomplete", kind)}
	}
	return matches[0], nil
}
