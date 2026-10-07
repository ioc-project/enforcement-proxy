package hostipc

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"
)

const parent = "00-0123456789abcdef0123456789abcdef-1111111111111111-01"

func server(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "host.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		serve(conn)
	}()
	return path
}

func TestPrivateFramePreservesBodyAndPublishedActivity(t *testing.T) {
	input := make(chan map[string]any, 1)
	path := server(t, func(conn net.Conn) {
		var length uint32
		if binary.Read(conn, binary.BigEndian, &length) != nil {
			return
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(conn, data); err != nil {
			return
		}
		var value map[string]any
		if json.Unmarshal(data, &value) != nil {
			return
		}
		input <- value
		response := []byte(`{"response":"answer"}`)
		_ = binary.Write(conn, binary.BigEndian, uint32(len(response)))
		_, _ = conn.Write(response)
	})
	value, err := Send(context.Background(), path, "peer", "{ \"message\": \"unchanged\" }", parent)
	if err != nil || value != "answer" {
		t.Fatalf("%q %v", value, err)
	}
	sent := <-input
	if sent["body"] != "{ \"message\": \"unchanged\" }" || sent["destination"] != "peer" {
		t.Fatal(sent)
	}
	activity := sent["activity"].(map[string]any)
	if activity["span_id"] != "1111111111111111" || activity["trace_id"] != "0123456789abcdef0123456789abcdef" {
		t.Fatal(activity)
	}
}

func TestRejectsAbsentMalformedAndOversizedReplies(t *testing.T) {
	for _, response := range []string{`{}`, `{"response":null}`, `{"unexpected":true}`, `{"response":"ok","error":"blocked"}`, `{"response":"ok"}{}`} {
		t.Run(response, func(t *testing.T) {
			path := server(t, func(conn net.Conn) {
				_ = binary.Write(conn, binary.BigEndian, uint32(len(response)))
				_, _ = conn.Write([]byte(response))
			})
			if _, err := Send(context.Background(), path, "peer", "{}", parent); err == nil {
				t.Fatal("accepted invalid reply")
			}
		})
	}
	path := server(t, func(conn net.Conn) { _ = binary.Write(conn, binary.BigEndian, uint32(1<<30)) })
	if _, err := Send(context.Background(), path, "peer", "{}", parent); err == nil {
		t.Fatal("accepted oversized frame")
	}
}

func TestTypedDenyAndCancellation(t *testing.T) {
	path := server(t, func(conn net.Conn) {
		data := []byte(`{"error":"blocked"}`)
		_ = binary.Write(conn, binary.BigEndian, uint32(len(data)))
		_, _ = conn.Write(data)
	})
	_, err := Send(context.Background(), path, "peer", "{}", parent)
	var denied *DispatchError
	if !errors.As(err, &denied) || denied.Code != "blocked" {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = Send(ctx, path, "peer", "{}", parent); err == nil {
		t.Fatal("canceled send accepted")
	}
}
