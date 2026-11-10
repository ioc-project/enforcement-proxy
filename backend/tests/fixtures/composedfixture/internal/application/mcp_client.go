// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package application

// The disposable application executes this real client inside its own container,
// using only its generated mTLS credentials or private native MCP IPC mount.
import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

var mcpInitialize = []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"canonical-runtime-qualification","version":"1"}}}`)
var mcpInitialized = []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)

func RunMCPCall(body []byte) (map[string]any, error) {
	if len(body) > 65536 || !json.Valid(body) {
		return nil, errors.New("invalid test MCP input")
	}
	if path := os.Getenv("MCP_NATIVE_SOCKET"); path != "" {
		connection, err := net.DialTimeout("unix", path, 5*time.Second)
		if err != nil {
			return nil, err
		}
		defer connection.Close()
		connection.SetDeadline(time.Now().Add(20 * time.Second))
		decoder := json.NewDecoder(connection)
		if _, err = connection.Write(append(bytes.Clone(mcpInitialize), '\n')); err != nil {
			return nil, err
		}
		var initialized map[string]any
		if err = decoder.Decode(&initialized); err != nil {
			return nil, err
		}
		if initialized["result"] == nil {
			return nil, errors.New("native MCP initialization failed")
		}
		if _, err = connection.Write(append(bytes.Clone(mcpInitialized), '\n')); err != nil {
			return nil, err
		}
		if _, err = connection.Write(append(bytes.Clone(body), '\n')); err != nil {
			return nil, err
		}
		var response map[string]any
		if err = decoder.Decode(&response); err != nil {
			return nil, err
		}
		return map[string]any{"status": 200, "response": response}, nil
	}
	endpoint := os.Getenv("MCP_SERVER_URL")
	if len(endpoint) < 8 || endpoint[:8] != "https://" {
		return nil, errors.New("MCP test client requires generated HTTPS steering")
	}
	ca, err := os.ReadFile(os.Getenv("HTTP_CA_FILE"))
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid generated MCP trust")
	}
	identity, err := tls.LoadX509KeyPair(os.Getenv("HTTP_CERT_FILE"), os.Getenv("HTTP_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{identity}, MinVersion: tls.VersionTLS12}, Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
	post := func(url string, body []byte) (int, any, error) {
		request, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		response, err := client.Do(request)
		if err != nil {
			return 0, nil, err
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil {
			return 0, nil, err
		}
		var value any
		if len(raw) != 0 && json.Unmarshal(raw, &value) != nil {
			value = string(raw)
		}
		return response.StatusCode, value, nil
	}
	control := os.Getenv("MCP_CONTROL_URL")
	if control == "" {
		control = endpoint
	}
	if status, _, err := post(control, mcpInitialize); err != nil || status != 200 {
		return nil, errors.New("HTTP MCP initialization failed")
	}
	if status, _, err := post(control, mcpInitialized); err != nil || status != 202 {
		return nil, errors.New("HTTP MCP initialization acknowledgement failed")
	}
	code, response, err := post(endpoint, body)
	if err != nil {
		return nil, err
	}
	return map[string]any{"status": code, "response": response}, nil
}
