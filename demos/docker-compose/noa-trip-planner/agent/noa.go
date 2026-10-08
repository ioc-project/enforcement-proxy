package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
)

type noaClient struct {
	url   string
	http  *http.Client
	calls atomic.Uint64
}

func boundedHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (c *noaClient) ask(ctx context.Context, question, thread string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{"question": question, "thread_id": thread, "debugging": false})
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.url, "/")+"/ask", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/json")
	c.calls.Add(1) // Independent destination-side HTTP attempts, including failures; no retries.
	metadata, _ := hostipc.MetadataFromContext(ctx)
	log.Printf("agent.executed agent=noa-planner traceparent=%s", metadata["traceparent"])
	response, err := c.http.Do(request)
	if err != nil {
		return "", fmt.Errorf("NOA request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("NOA returned HTTP %d", response.StatusCode)
	}
	const limit = 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return "", fmt.Errorf("read NOA response: %w", err)
	}
	if len(data) > limit {
		return "", fmt.Errorf("NOA response exceeds 1 MiB")
	}
	if !json.Valid(data) {
		return "", fmt.Errorf("NOA returned invalid JSON")
	}
	return string(data), nil
}
