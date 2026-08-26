package filter

import (
	"context"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"testing"
)

type client struct{}

func (client) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	return req.ActionAllow, nil
}
func (client) Close() error { return nil }

type repo struct{}

func (repo) Create(context.Context, req.Record) error          { return nil }
func (repo) Update(context.Context, req.Record) error          { return nil }
func (repo) Get(context.Context, string) (req.Record, error)   { return req.Record{}, nil }
func (repo) List(context.Context, req.Query) (req.Page, error) { return req.Page{}, nil }
func (repo) Filters(context.Context) (req.Filters, error)      { return req.Filters{}, nil }
func TestProcessDelegatesToMediation(t *testing.T) {
	out, err := Filter{Mediation: mediation.Service{CF: client{}, Store: repo{}}}.Process(context.Background(), Request{})
	if err != nil || !out.Allow || out.RecordID == "" {
		t.Fatalf("result=%#v err=%v", out, err)
	}
}

type staticProvider struct {
	metadata mediation.Metadata
	ok       bool
}

func (p staticProvider) Resolve(context.Context, mediation.Attributes) (mediation.Metadata, bool) {
	return p.metadata, p.ok
}
func TestProcessConfiguredUsesSameMetadataContract(t *testing.T) {
	out, configured, err := Filter{Mediation: mediation.Service{CF: client{}, Store: repo{}}, Metadata: staticProvider{metadata: mediation.Metadata{ItemKind: "http-harness"}, ok: true}}.ProcessConfigured(context.Background(), mediation.Attributes{Protocol: "HTTP/1.1", Route: "/configured"}, "application/json", nil, "trace")
	if err != nil || !configured || !out.Allow {
		t.Fatalf("result=%#v configured=%v err=%v", out, configured, err)
	}
}

func TestCompleteUpstreamDelegatesToMediation(t *testing.T) {
	f := Filter{Mediation: mediation.Service{CF: client{}, Store: repo{}}}
	out, err := f.Process(context.Background(), Request{})
	if err != nil || !out.Allow {
		t.Fatalf("Process: result=%#v err=%v", out, err)
	}
	if err := f.CompleteUpstream(context.Background(), out); err != nil {
		t.Fatalf("CompleteUpstream: %v", err)
	}
}
