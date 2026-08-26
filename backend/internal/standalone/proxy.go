// Package standalone provides the development/supervisor HTTP adapter.
package standalone

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

type Config struct {
	Upstream     *url.URL
	MaxBodyBytes int64
	Metadata     mediation.MetadataProvider
}
type Proxy struct {
	config    Config
	mediation mediation.Service
	forward   *httputil.ReverseProxy
}

func New(c Config, m mediation.Service) (*Proxy, error) {
	if c.Upstream == nil {
		return nil, errors.New("standalone: upstream is required")
	}
	if c.Metadata == nil {
		return nil, errors.New("standalone: mediation metadata provider is required")
	}
	if c.MaxBodyBytes <= 0 {
		c.MaxBodyBytes = 10 << 20
	}
	return &Proxy{config: c, mediation: m, forward: httputil.NewSingleHostReverseProxy(c.Upstream)}, nil
}
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	trace, traceID, restarted := normalizedTraceparent(r.Header.Get("traceparent"))
	r.Header.Set("traceparent", trace)
	if restarted {
		r.Header.Del("tracestate")
	}
	body, err := readBounded(w, r, p.config.MaxBodyBytes)
	if err != nil {
		return
	}
	metadata, configured := p.config.Metadata.Resolve(r.Context(), mediation.Attributes{Protocol: r.Proto, Route: r.URL.Path})
	if !configured {
		r.Body = io.NopCloser(bytes.NewReader(body))
		p.forward.ServeHTTP(w, r)
		return
	}
	decision, err := p.mediation.Mediate(r.Context(), mediation.Input{MASID: metadata.MASID, SourceAgentID: metadata.SourceAgentID, DestinationAgentID: metadata.DestinationAgentID, TraceID: traceID, Protocol: r.Proto, Route: r.URL.Path, ItemKind: metadata.ItemKind, OperatingModel: metadata.OperatingModel, ContentType: r.Header.Get("Content-Type"), Body: body})
	if err != nil {
		if errors.Is(err, mediation.ErrUnsupportedDisposition) {
			http.Error(w, "CF disposition requires a content-bearing contract", http.StatusBadGateway)
		} else {
			http.Error(w, "enforcement unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	if !decision.Allow {
		http.Error(w, "blocked by enforcement", http.StatusForbidden)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	forward := *p.forward
	forward.ModifyResponse = func(_ *http.Response) error { return p.mediation.CompleteUpstream(r.Context(), decision.Record) }
	forward.ServeHTTP(w, r)
}

// StaticRouteMetadata is a development-only provider. It intentionally maps
// explicitly configured HTTP paths to caller-supplied metadata and makes no
// assertion that those paths carry L9 or tool-call payloads.
type StaticRouteMetadata struct{ Routes map[string]mediation.Metadata }

func (p StaticRouteMetadata) Resolve(_ context.Context, in mediation.Attributes) (mediation.Metadata, bool) {
	m, ok := p.Routes[in.Route]
	return m, ok
}
func readBounded(w http.ResponseWriter, r *http.Request, max int64) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "unable to read body", http.StatusBadRequest)
		}
		return nil, err
	}
	return b, nil
}
func newTraceparent() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "00-" + hex.EncodeToString(b[:16]) + "-" + hex.EncodeToString(b[16:]) + "-01"
}
func normalizedTraceparent(v string) (string, string, bool) {
	parts := strings.Split(v, "-")
	if len(parts) >= 4 && isLowerHex(parts[0], 2) && parts[0] != "ff" && isLowerHex(parts[1], 32) && isLowerHex(parts[2], 16) && isLowerHex(parts[3], 2) && !allZero(parts[1]) && !allZero(parts[2]) {
		if parts[0] == "00" && len(parts) == 4 {
			return v, parts[1], false
		}
		if parts[0] != "00" && len(v) >= 55 {
			return "00-" + parts[1] + "-" + parts[2] + "-" + parts[3], parts[1], false
		}
	}
	generated := newTraceparent()
	return generated, strings.Split(generated, "-")[1], true
}
func isLowerHex(v string, want int) bool {
	if len(v) != want {
		return false
	}
	for _, r := range v {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
func allZero(v string) bool {
	for _, r := range v {
		if r != '0' {
			return false
		}
	}
	return true
}
