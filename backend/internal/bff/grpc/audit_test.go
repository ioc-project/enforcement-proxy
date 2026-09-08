package grpc

import (
	"context"
	"errors"
	"testing"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type failingStore struct{ err error }

func (s failingStore) Create(context.Context, req.Record) error          { return s.err }
func (s failingStore) Update(context.Context, req.Record) error          { return s.err }
func (s failingStore) Get(context.Context, string) (req.Record, error)   { return req.Record{}, s.err }
func (s failingStore) List(context.Context, req.Query) (req.Page, error) { return req.Page{}, s.err }
func (s failingStore) Filters(context.Context) (req.Filters, error)      { return req.Filters{}, s.err }

type queryStore struct{ query req.Query }

func (s *queryStore) Get(context.Context, string) (req.Record, error) {
	return req.Record{}, req.ErrNotFound
}
func (s *queryStore) List(_ context.Context, q req.Query) (req.Page, error) {
	s.query = q
	return req.Page{}, nil
}
func (*queryStore) Filters(context.Context) (req.Filters, error) { return req.Filters{}, nil }

func TestRecordToProtoPreservesAppliedSemantics(t *testing.T) {
	got := toProto(req.Record{ID: "id", ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled})
	if got.GetReturnedDisposition() == 0 || got.GetAppliedOutcome() == 0 || got.GetUpstreamInvocation() == 0 {
		t.Fatalf("lost enums %#v", got)
	}
}

func TestGetAuditRecordReturnsInternalForRepositoryFailure(t *testing.T) {
	server := NewAuditServer(bff.AuditService{Store: failingStore{err: errors.New("database unavailable")}})
	_, err := server.GetAuditRecord(context.Background(), &api.GetAuditRecordRequest{AuditRecordId: "audit"})
	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.Internal)
	}
}

func TestListAuditRecordsRejectsInvalidPageToken(t *testing.T) {
	server := NewAuditServer(bff.AuditService{Store: failingStore{err: errors.New("repository should not be called")}})
	_, err := server.ListAuditRecords(context.Background(), &api.ListAuditRecordsRequest{PageToken: "not-a-page-token"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.InvalidArgument)
	}
}

func TestListAuditRecordsLeavesUnspecifiedEnumsUnfiltered(t *testing.T) {
	store := &queryStore{}
	server := NewAuditServer(bff.AuditService{Store: store})
	if _, err := server.ListAuditRecords(context.Background(), &api.ListAuditRecordsRequest{}); err != nil {
		t.Fatalf("ListAuditRecords: %v", err)
	}
	if store.query.Disposition != "" || store.query.Outcome != "" {
		t.Fatalf("query=%#v, want no disposition or outcome filter", store.query)
	}
}
