package envoy

import (
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"testing"
	"time"
)

func TestExternalJSONRPCPollingDoesNotAuthorizeAgain(t *testing.T) {
	for _, method := range []string{"GetTask", "SendMessage"} {
		t.Run(method, func(t *testing.T) {
			routes := routeConfig()
			routes.Routes[0].ActivityProfile = "external"
			routes.Routes[0].JSONRPCMethods = []string{"SendMessage"}
			if err := routes.Validate(); err != nil {
				t.Fatal(err)
			}
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 200}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			status := f.DecodeData([]byte(`{"jsonrpc":"2.0","method":"`+method+`","params":{}}`), true)
			if method == "GetTask" {
				if status != Continue || len(client.requests) != 0 {
					t.Fatal("polling was mediated")
				}
				return
			}
			if status != Running {
				t.Fatal("work bypassed mediation")
			}
			select {
			case <-cb.result:
			case <-time.After(time.Second):
				t.Fatal("missing decision")
			}
			request := <-client.requests
			if request.SpanID != "2222222222222222" {
				t.Fatal("external activity was replaced")
			}
		})
	}
}
