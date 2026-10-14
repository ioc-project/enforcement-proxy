package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
)

func exchange(ctx context.Context, c *http.Client, method, endpoint string, body any, result any) error {
	var b io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		b = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, endpoint, b)
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s returned HTTP %d", method, resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 1048576)).Decode(result)
	}
	return nil
}

type storeClient struct {
	base   string
	client *http.Client
}

func (s *storeClient) read(ctx context.Context, r *cev1.EvaluateRequest) error {
	q := url.Values{"mas_id": {r.MasId}, "trace_id": {r.TraceId}, "limit": {"100"}}
	if r.SessionId != "" {
		q.Set("session_id", r.SessionId)
	}
	var out struct {
		Findings []json.RawMessage `json:"findings"`
	}
	if err := exchange(ctx, s.client, "GET", s.base+"/api/v1/cognition-store/findings?"+q.Encode(), nil, &out); err != nil {
		return err
	}
	if out.Findings == nil {
		return fmt.Errorf("findings list missing")
	}
	return nil
}
func (s *storeClient) write(ctx context.Context, r *cev1.EvaluateRequest, out *cev1.EvaluateResponse, ruleID string) error {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	outcome := "ALLOW"
	if out.Outcome == cev1.Decision_DECISION_DENY {
		outcome = "DENY"
	}
	body := map[string]any{"finding_id": hex.EncodeToString(id[:]), "mas_id": r.MasId, "trace_id": r.TraceId, "session_id": r.SessionId, "outcome": outcome, "reason": ruleID + ": " + out.Reason, "source_agent_id": r.SourceAgentId, "destination_agent_id": r.DestinationAgentId, "action_class": r.ActionClass.String(), "direction": r.Direction.String(), "timestamp": out.Timestamp}
	var result struct {
		Success bool `json:"success"`
	}
	if err := exchange(ctx, s.client, "POST", s.base+"/api/v1/cognition-store/findings", body, &result); err != nil {
		return err
	}
	if !result.Success {
		return fmt.Errorf("store did not acknowledge finding")
	}
	return nil
}

type lifecycle struct {
	base, address, name, version string
	client                       *http.Client
}

// healthy reports whether CFN answers its own health endpoint. The lifecycle loop holds register and
// heartbeat until it does, so a CFN that is starting or restarting is one message, not an error per second.
func (l *lifecycle) healthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.base+"/api/internal/diagnostics/health", nil)
	if err != nil {
		return false
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (l *lifecycle) register(ctx context.Context) (string, error) {
	version := l.version
	if version == "" {
		version = "reference-v1"
	}
	body := map[string]any{"name": l.name, "version": version, "ce_type": "CASA", "base_url": l.address, "endpoint": "ioc.ce.v1.CognitionEngine", "mas_auto_associate": true}
	raw, _ := json.Marshal(body)
	r, err := http.NewRequestWithContext(ctx, "POST", l.base+"/api/cognition-engine", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := l.client.Do(r)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var result struct {
		ID       string `json:"ce_id"`
		Existing string `json:"existing_ce_id"`
		Detail   struct {
			Existing string `json:"existing_ce_id"`
		} `json:"detail"`
	}
	if resp.StatusCode != http.StatusConflict && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return "", fmt.Errorf("registration HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&result); err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusConflict {
		id := result.Detail.Existing
		if id == "" {
			id = result.Existing
		}
		if id == "" {
			return "", fmt.Errorf("conflict without CE id")
		}
		err := exchange(ctx, l.client, "PATCH", l.base+"/api/cognition-engine/"+url.PathEscape(id), map[string]string{"base_url": l.address, "endpoint": "ioc.ce.v1.CognitionEngine"}, nil)
		return id, err
	}
	if result.ID == "" {
		return "", fmt.Errorf("registration without CE id")
	}
	return result.ID, nil
}
func (l *lifecycle) heartbeat(ctx context.Context, id string) error {
	return exchange(ctx, l.client, "PUT", l.base+"/api/cognition-engine/"+url.PathEscape(id)+"/heartbeat", map[string]string{}, nil)
}
