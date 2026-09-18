package grpc

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	gogrpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
)

func TestAuditDispositionHTTPSelection(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		want        req.Action
		status      int
	}{
		{"omitted", "", "", 200},
		{"legacy zero", "disposition=DISPOSITION_ACTION_UNSPECIFIED", "", 200},
		{"false", "unspecified_disposition_only=false", "", 200},
		{"unspecified", "unspecified_disposition_only=true", req.ActionUnspecified, 200},
		{"allow", "disposition=DISPOSITION_ACTION_ALLOW", req.ActionAllow, 200},
		{"block", "disposition=DISPOSITION_ACTION_BLOCK", req.ActionBlock, 200},
		{"conflict", "unspecified_disposition_only=true&disposition=DISPOSITION_ACTION_ALLOW", "", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &queryStore{}
			mux := runtime.NewServeMux()
			if err := api.RegisterAuditServiceHandlerServer(context.Background(), mux, NewAuditServer(bff.AuditService{Store: store}, nil)); err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-records?"+tc.query, nil))
			if response.Code != tc.status {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, tc.status)
			}
			if store.query.Disposition != tc.want {
				t.Fatalf("disposition=%q, want %q", store.query.Disposition, tc.want)
			}
		})
	}
}

func TestAuditDispositionGRPCRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store := &queryStore{}
	listener := bufconn.Listen(1024 * 1024)
	server := gogrpc.NewServer()
	api.RegisterAuditServiceServer(server, NewAuditServer(bff.AuditService{Store: store}, nil))
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := gogrpc.NewClient("passthrough:///audit", gogrpc.WithTransportCredentials(insecure.NewCredentials()), gogrpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := api.NewAuditServiceClient(conn)
	for _, tc := range []struct {
		name    string
		request *api.ListAuditRecordsRequest
		want    req.Action
		code    codes.Code
	}{
		{"omitted", &api.ListAuditRecordsRequest{}, "", codes.OK},
		{"legacy zero", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED}, "", codes.OK},
		{"unspecified", &api.ListAuditRecordsRequest{UnspecifiedDispositionOnly: true}, req.ActionUnspecified, codes.OK},
		{"allow", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_ALLOW}, req.ActionAllow, codes.OK},
		{"block", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_BLOCK}, req.ActionBlock, codes.OK},
		{"conflict", &api.ListAuditRecordsRequest{UnspecifiedDispositionOnly: true, Disposition: api.DispositionAction_DISPOSITION_ACTION_BLOCK}, "", codes.InvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.ListAuditRecords(ctx, tc.request)
			if status.Code(err) != tc.code {
				t.Fatalf("error=%v, want code %v", err, tc.code)
			}
			if tc.code == codes.OK && store.query.Disposition != tc.want {
				t.Fatalf("disposition=%q, want %q", store.query.Disposition, tc.want)
			}
		})
	}
}
