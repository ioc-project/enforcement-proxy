//go:build slim

package agentbridge

import (
	"context"
	"github.com/agntcy/slim-bindings-go/slimrpc"
	"testing"
)

func TestTraceContext(t *testing.T) {
	const valid = "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"
	for _, input := range []string{valid, "", "bad", "00-00000000000000000000000000000000-0123456789abcdef-01", "00-0123456789ABCDEF0123456789abcdef-0123456789abcdef-01"} {
		t.Run(input, func(t *testing.T) {
			metadata := map[string]string{"traceparent": input, "tracestate": "vendor=value"}
			ctx, cancel := context.WithCancel(slimrpc.WithMetadata(context.Background(), metadata))
			got, id, err := correlate(ctx)
			if err != nil {
				t.Fatal(err)
			}
			outgoing, _ := slimrpc.MetadataFromContext(got)
			if len(id) != 32 || len(outgoing["traceparent"]) != 55 {
				t.Fatalf("invalid correlation %q %v", id, outgoing)
			}
			if input == valid {
				if id != "0123456789abcdef0123456789abcdef" || outgoing["traceparent"] != valid || outgoing["tracestate"] != "vendor=value" {
					t.Fatalf("lost trace: %v", outgoing)
				}
			} else {
				if outgoing["tracestate"] != "" {
					t.Fatal("retained tracestate without a valid parent")
				}
				_, second, err := correlate(ctx)
				if err != nil || second == id {
					t.Fatal("generated trace reused")
				}
			}
			if metadata["traceparent"] != input {
				t.Fatal("mutated incoming metadata")
			}
			cancel()
			if got.Err() != context.Canceled {
				t.Fatal("lost cancellation")
			}
		})
	}
}
