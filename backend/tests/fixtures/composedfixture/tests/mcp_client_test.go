// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package application_test

import (
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/fixtures/composedfixture/internal/application"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeMCPClientCarriesExactCallOverPrivateSocket(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "ioc-mcp-client-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	path := filepath.Join(root, "mcp.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("MCP_NATIVE_SOCKET", path)
	done := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer connection.Close()
		decoder, encoder := json.NewDecoder(connection), json.NewEncoder(connection)
		for _, method := range []string{"initialize", "notifications/initialized", "tools/call"} {
			var request map[string]any
			if err = decoder.Decode(&request); err != nil {
				done <- err
				return
			}
			if request["method"] != method {
				done <- fmt.Errorf("method=%v", request["method"])
				return
			}
			if method == "initialize" {
				encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"protocolVersion": "2025-11-25"}})
			}
			if method == "tools/call" {
				params := request["params"].(map[string]any)
				if params["name"] != "calculate" || params["_meta"].(map[string]any)["traceparent"] != "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01" {
					done <- fmt.Errorf("call metadata changed")
					return
				}
				encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": 2, "result": map[string]any{"content": []any{map[string]string{"type": "text", "text": "effect-proof"}}}})
			}
		}
		done <- nil
	}()
	response, err := application.RunMCPCall([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"calculate","arguments":{"message":"effect-proof"},"_meta":{"traceparent":"00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if response["status"] != 200 || response["response"].(map[string]any)["result"] == nil {
		t.Fatal("native result missing")
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}
