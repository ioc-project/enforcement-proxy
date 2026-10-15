package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type flowStore struct {
	query   req.AuditFlowQuery
	err     error
	traceID string
}

func (s *flowStore) ListAuditFlows(_ context.Context, q req.AuditFlowQuery) (req.AuditFlowPage, error) {
	s.query = q
	return req.AuditFlowPage{Total: 3, NextOffset: q.Offset + q.PageSize, Flows: []req.AuditFlowSummary{{TraceID: "historical-id", FirstRecordedAt: time.Unix(1, 0), LastRecordedAt: time.Unix(2, 0), RecordCount: 2, SpanCount: 1, SourceAgentIDs: []string{"executor", "planner"}, DestinationAgentIDs: []string{"executor", "tool"}, Outcomes: req.AuditFlowOutcomeCounts{Blocked: 2}}}}, s.err
}
func (s *flowStore) GetAuditFlow(_ context.Context, id string) (req.AuditFlowDetail, error) {
	s.traceID = id
	return req.AuditFlowDetail{}, s.err
}
func (s *flowStore) AuditFlowFilters(_ context.Context, q req.AuditFlowQuery) (req.AuditFlowFilters, error) {
	s.query = q
	return req.AuditFlowFilters{}, s.err
}
func (s *flowStore) ListAuditFlowRecords(_ context.Context, id string, size, offset int) (req.Page, error) {
	s.traceID = id
	s.query = req.AuditFlowQuery{PageSize: size, Offset: offset}
	return req.Page{}, s.err
}

func TestHTTPGatewayPreservesOpaqueFlowIDs(t *testing.T) {
	store := &flowStore{}
	gateway := NewHTTPGateway()
	if err := api.RegisterAuditFlowServiceHandlerServer(context.Background(), gateway.ServeMux, NewAuditFlowServer(bff.AuditFlowService{Store: store})); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a/b", "a%2Fb", "50%", "a?b#c", "plus+id", "unicode-α", " leading trailing ", "literal//empty", "a:b"} {
		for _, suffix := range []string{"/detail", "/audit-records"} {
			r := httptest.NewRequest(http.MethodGet, "/v1/audit-flows/"+url.PathEscape(id)+suffix, nil)
			originalRawPath := r.URL.RawPath
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, r)
			if response.Code != 200 || store.traceID != id || r.URL.RawPath != originalRawPath {
				t.Fatalf("id=%q suffix=%q HTTP=%d captured=%q body=%s", id, suffix, response.Code, store.traceID, response.Body)
			}
		}
	}
}

func TestAuditFlowValidationBeforeStore(t *testing.T) {
	server := NewAuditFlowServer(bff.AuditFlowService{}) // Invalid calls must not reach a store.
	for _, in := range []*api.ListAuditFlowsRequest{
		{PageSize: -1}, {PageSize: 101}, {PageToken: "-1"}, {PageToken: "bad"},
		{Selection: &api.AuditFlowSelection{Outcome: api.AppliedOutcome(999)}},
		{Selection: &api.AuditFlowSelection{Disposition: api.DispositionAction(999)}},
		{Selection: &api.AuditFlowSelection{UnspecifiedOutcomeOnly: true, Outcome: api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED}},
		{Selection: &api.AuditFlowSelection{UnspecifiedDispositionOnly: true, Disposition: api.DispositionAction_DISPOSITION_ACTION_ALLOW}},
	} {
		if _, err := server.ListAuditFlows(context.Background(), in); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("request=%+v error=%v", in, err)
		}
	}
	if _, err := server.GetAuditFlowDetail(context.Background(), &api.GetAuditFlowDetailRequest{TraceId: "  "}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	if _, err := server.ListAuditFlowRecords(context.Background(), &api.ListAuditFlowRecordsRequest{TraceId: "old-id", PageToken: "-1"}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
}

func TestAuditFlowPaginationAndUnspecifiedSelectors(t *testing.T) {
	store := &flowStore{}
	server := NewAuditFlowServer(bff.AuditFlowService{Store: store})
	out, err := server.ListAuditFlows(context.Background(), &api.ListAuditFlowsRequest{PageSize: 1, PageToken: "2", Selection: &api.AuditFlowSelection{UnspecifiedOutcomeOnly: true, UnspecifiedDispositionOnly: true}})
	if err != nil || store.query.Offset != 2 || store.query.PageSize != 1 || store.query.Outcome != req.OutcomeUnspecified || store.query.Disposition != req.ActionUnspecified || out.NextPageToken != "3" || out.TotalSize != 3 || out.Flows[0].Outcomes.Blocked != 2 {
		t.Fatalf("query=%+v out=%+v error=%v", store.query, out, err)
	}
	if _, err := server.ListAuditFlows(context.Background(), &api.ListAuditFlowsRequest{}); err != nil || store.query.PageSize != 10 || store.query.Outcome != "" || store.query.Disposition != "" {
		t.Fatalf("defaults query=%+v error=%v", store.query, err)
	}
	if _, err := server.ListAuditFlowRecords(context.Background(), &api.ListAuditFlowRecordsRequest{TraceId: "legacy-id"}); err != nil || store.query.PageSize != 10 {
		t.Fatal(err)
	}
}

func TestAuditFlowReadErrorsDoNotLeakDatabaseDetails(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code codes.Code
	}{{req.ErrNotFound, codes.NotFound}, {errors.New("secret SQL connection details"), codes.Internal}} {
		server := NewAuditFlowServer(bff.AuditFlowService{Store: &flowStore{err: tc.err}})
		_, err := server.GetAuditFlowDetail(context.Background(), &api.GetAuditFlowDetailRequest{TraceId: "historical-id"})
		if status.Code(err) != tc.code || strings.Contains(err.Error(), "secret") {
			t.Fatalf("error=%v", err)
		}
	}
}

func TestAuditFlowHTTPExposesEndpointRoles(t *testing.T) {
	gateway := NewHTTPGateway()
	if err := api.RegisterAuditFlowServiceHandlerServer(context.Background(), gateway.ServeMux, NewAuditFlowServer(bff.AuditFlowService{Store: &flowStore{}})); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-flows", nil))
	var body struct {
		Flows []struct {
			SourceAgentIDs      []string `json:"sourceAgentIds"`
			DestinationAgentIDs []string `json:"destinationAgentIds"`
		} `json:"flows"`
	}
	if response.Code != 200 {
		t.Fatalf("HTTP %d: %s", response.Code, response.Body)
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Flows) != 1 || strings.Join(body.Flows[0].SourceAgentIDs, ",") != "executor,planner" || strings.Join(body.Flows[0].DestinationAgentIDs, ",") != "executor,tool" {
		t.Fatalf("endpoint roles: %s", response.Body)
	}
}
