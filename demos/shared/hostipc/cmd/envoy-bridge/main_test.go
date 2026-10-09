package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
)

const carrier = "00-11111111111111111111111111111111-2222222222222222-01"
const body = `{"metadata":{"observe":{"traceparent":"00-11111111111111111111111111111111-2222222222222222-01"}},"parts":[{"text":"Porto amanhã"}]}`

func TestSenderSelectsOnlyRegisteredSpecialist(t *testing.T) {
	for _, destination := range []string{"noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent", "unknown"} {
		t.Run(destination, func(t *testing.T) {
			left, right := net.Pipe()
			selected := ""
			routes := map[string]sendFunc{}
			for _, name := range []string{"noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"} {
				name := name
				routes[name] = func(context.Context, string, string) (string, error) { selected = name; return name, nil }
			}
			done := make(chan struct{})
			go func() { defer close(done); handleSenderRoutes(left, routes) }()
			if err := writeFrame(right, map[string]any{"destination": destination, "body": body, "activity": hostipc.Activity{TraceID: strings.Repeat("1", 32), SpanID: strings.Repeat("2", 16)}}, 128*1024); err != nil {
				t.Fatal(err)
			}
			var result struct{ Response, Error string }
			if err := readFrame(right, 1024*1024, &result); err != nil {
				t.Fatal(err)
			}
			right.Close()
			<-done
			if destination == "unknown" {
				if selected != "" || result.Error != "invalid_context" {
					t.Fatalf("unregistered dispatch: %+v %s", result, selected)
				}
			} else if selected != destination || result.Response != destination {
				t.Fatalf("wrong specialist: %+v %s", result, selected)
			}
		})
	}
}

func TestSenderBindsDestinationAndActivityBeforeHTTP(t *testing.T) {
	for _, tc := range []struct{ dest, span, code string }{
		{"noa-schedule-agent", "2222222222222222", ""},
		{"other", "2222222222222222", "invalid_context"},
		{"noa-schedule-agent", "3333333333333333", "invalid_context"},
	} {
		left, right := net.Pipe()
		calls := 0
		done := make(chan struct{})
		go func() {
			defer close(done)
			handleSender(left, "noa-schedule-agent", func(ctx context.Context, b, p string) (string, error) {
				calls++
				if b != body || p != carrier {
					t.Error("changed held bytes/carrier")
				}
				return "answer", nil
			})
		}()
		raw, _ := json.Marshal(map[string]any{"destination": tc.dest, "body": body, "activity": map[string]string{"trace_id": strings.Repeat("1", 32), "span_id": tc.span}})
		_ = binary.Write(right, binary.BigEndian, uint32(len(raw)))
		_, _ = right.Write(raw)
		var result struct{ Response, Error string }
		if err := readFrame(right, 1024*1024, &result); err != nil {
			t.Fatal(err)
		}
		right.Close()
		<-done
		if result.Error != tc.code || calls != map[bool]int{true: 1, false: 0}[tc.code == ""] {
			t.Fatalf("%+v calls=%d", result, calls)
		}
	}
}

func TestSenderPreservesBlockAndUnavailableErrors(t *testing.T) {
	for _, code := range []string{"blocked", "authorization_unavailable"} {
		left, right := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			handleSender(left, "noa-schedule-agent", func(context.Context, string, string) (string, error) { return "", &hostipc.DispatchError{Code: code} })
		}()
		raw, _ := json.Marshal(map[string]any{"destination": "noa-schedule-agent", "body": body, "activity": map[string]string{"trace_id": strings.Repeat("1", 32), "span_id": strings.Repeat("2", 16)}})
		_ = binary.Write(right, binary.BigEndian, uint32(len(raw)))
		_, _ = right.Write(raw)
		var result struct{ Error string }
		if err := readFrame(right, 1024*1024, &result); err != nil {
			t.Fatal(err)
		}
		right.Close()
		<-done
		if result.Error != code {
			t.Fatal(result)
		}
	}
}

func TestReceiverPreservesBytesAndRejectsUnboundActivity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]string, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		var frame map[string]string
		_ = readFrame(c, 128*1024, &frame)
		received <- frame
		_ = writeFrame(c, map[string]string{"response": "done"}, 65536)
	}()
	handler := receiverHandler(path)
	bad := httptest.NewRequest("POST", "/", strings.NewReader(body))
	bad.Header.Set("traceparent", strings.Replace(carrier, "2222222222222222", "3333333333333333", 1))
	reply := httptest.NewRecorder()
	handler.ServeHTTP(reply, bad)
	if reply.Code != 400 {
		t.Fatal(reply.Code)
	}
	good := httptest.NewRequest("POST", "/", strings.NewReader(body))
	good.Header.Set("traceparent", carrier)
	reply = httptest.NewRecorder()
	handler.ServeHTTP(reply, good)
	if reply.Code != 200 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	frame := <-received
	if frame["body"] != body || frame["traceparent"] != carrier {
		t.Fatal(frame)
	}
}

func TestFrameRejectsOversizeAndTrailingJSON(t *testing.T) {
	for _, raw := range []string{`{} {}`, strings.Repeat("x", 129)} {
		var buffer strings.Builder
		_ = binary.Write(&buffer, binary.BigEndian, uint32(len(raw)))
		buffer.WriteString(raw)
		var value map[string]string
		if readFrame(strings.NewReader(buffer.String()), 128, &value) == nil {
			t.Fatal("invalid frame accepted")
		}
	}
	var value any
	if !errors.Is(readFrame(strings.NewReader(""), 128, &value), io.EOF) {
		t.Fatal("missing frame accepted")
	}
}
