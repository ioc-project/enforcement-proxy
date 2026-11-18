// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime_test

import (
	"context"
	"encoding/json"
	guardruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard/runtime"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProxySessionClosesBeforeStartAndOnDisconnect(t *testing.T) {
	directory, err := os.MkdirTemp("/tmp", "guard-session-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(directory)
	listener, err := net.Listen("unix", filepath.Join(directory, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	changes := make(chan bool, 16)
	go func() {
		_ = guardruntime.ServeControl(listener, "generation", func(open bool) error { changes <- open; return nil })
	}()
	expect := func(want bool) {
		t.Helper()
		select {
		case got := <-changes:
			if got != want {
				t.Fatalf("gate=%v want %v", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("gate transition absent")
		}
	}
	expect(false)
	conn, err := net.Dial("unix", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
	send := func(action string) {
		t.Helper()
		if err := enc.Encode(guardruntime.ControlMessage{Action: action, Generation: "generation"}); err != nil {
			t.Fatal(err)
		}
		var ack map[string]bool
		if err := dec.Decode(&ack); err != nil || !ack["ok"] {
			t.Fatal("missing gate acknowledgment", err)
		}
	}
	send("block")
	expect(false)
	send("open")
	expect(true)
	conn.Close()
	expect(false)
}

func TestProxyConfigurationKeepsResponseFramingAndCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Close {
			// Model the observed reserved-port fence: closing the admin socket can
			// leave a large response incomplete. A persistent exchange must finish.
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte(`{"configs":`))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"configs":[]}`))
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := guardruntime.ReadProxyConfiguration(ctx, server.URL)
	if err != nil || string(got) != `{"configs":[]}` {
		t.Fatalf("configuration response incomplete: %s %v", got, err)
	}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if _, err := guardruntime.ReadProxyConfiguration(cancelled, server.URL); err == nil {
		t.Fatal("cancelled configuration probe succeeded")
	}
}
