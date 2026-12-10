// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package cfenforcement adapts the public CF enforcement gRPC contract.
package cfenforcement

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/logging"
	cfpb "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrUnsupportedAction = errors.New("cf enforcement: unsupported disposition action")

// ErrUnregisteredExtraKey reports an `extra` key the contract registry does
// not allocate. Per ADR 0031 an unregistered key is a defect, so it fails the
// submit rather than reaching CF as an untyped side channel.
var ErrUnregisteredExtraKey = errors.New("cf enforcement: unregistered extra key")

type Request struct {
	Direction                                                 req.Direction // Defaults to REQUEST for pre-call clients.
	MASID, SourceAgentID, DestinationAgentID, TraceID, SpanID string
	Protocol                                                  string
	// Extra carries registered keys from the Enforcement contract's key
	// registry (ADR 0031): transport, item kind, adapter and Observe/L9
	// correlation. See registry.go.
	Extra map[string]string
}
type Client interface {
	GetDisposition(context.Context, Request) (req.Action, error)
	Close() error
}
type Config struct {
	Address        string
	Timeout        time.Duration
	AllowPlaintext bool
	TLSConfig      *tls.Config
	tlsFiles       *tlsFiles
}
type client struct {
	rpc     cfpb.EnforcementClient
	conn    *grpc.ClientConn
	timeout time.Duration
}

type retryingClient struct {
	config Config
	dial   func(context.Context, Config) (Client, error)

	mu       sync.Mutex
	client   Client
	attempt  *dialAttempt
	closed   bool
	closedCh chan struct{}
}

// A dial belongs to the client, not its first caller. Every waiter can leave
// independently; the shared attempt is bounded by Config.Timeout and Close.
type dialAttempt struct {
	done   chan struct{}
	cancel context.CancelFunc
	client Client
	err    error
}

func timeoutOrDefault(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return 2 * time.Second
	}
	return timeout
}

func Dial(ctx context.Context, c Config) (Client, error) {
	if c.Address == "" {
		return nil, fmt.Errorf("cf enforcement: address is required")
	}
	if c.Timeout <= 0 {
		c.Timeout = 2 * time.Second
	}
	var err error
	c.TLSConfig, err = c.ResolveTLS()
	if err != nil {
		return nil, err
	}
	var creds credentials.TransportCredentials
	if c.AllowPlaintext {
		creds = insecure.NewCredentials()
	} else {
		creds = credentials.NewTLS(c.TLSConfig)
	}
	dialCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	// grpc.NewClient does not support WithBlock; keeping DialContext ensures the proxy fails fast
	// at startup when CF is unreachable rather than deferring the failure to the first RPC call.
	// Migrate when grpc-go exposes a blocking-connect alternative. //nolint:staticcheck
	conn, err := grpc.DialContext(dialCtx, c.Address, grpc.WithTransportCredentials(creds), grpc.WithBlock()) //nolint:staticcheck
	if err != nil {
		return nil, fmt.Errorf("cf enforcement: dial: %w", err)
	}
	return &client{rpc: cfpb.NewEnforcementClient(conn), conn: conn, timeout: c.Timeout}, nil
}
func NewForClient(rpc cfpb.EnforcementClient, timeout time.Duration) Client {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return &client{rpc: rpc, timeout: timeout}
}

// NewRetryingClient permits the sidecar to start while CF is unavailable.
// Concurrent mediations share one bounded connection attempt. A later mediation
// retries after a failed attempt; each mediation has one total wait/dial/RPC budget.
func NewRetryingClient(config Config) *retryingClient {
	return NewRetryingClientWithDialer(config, Dial)
}

// NewRetryingClientWithDialer uses a host-provided connection factory while
// retaining shared attempts, cancellation and the configured total RPC budget.
// A nil factory uses Dial.
func NewRetryingClientWithDialer(config Config, dialer func(context.Context, Config) (Client, error)) *retryingClient {
	if dialer == nil {
		dialer = Dial
	}
	return &retryingClient{config: config, dial: dialer}
}

func (c *retryingClient) GetDisposition(ctx context.Context, r Request) (req.Action, error) {
	if _, err := ValidateExtra(r.Extra); err != nil {
		return req.ActionUnspecified, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeoutOrDefault(c.config.Timeout))
	defer cancel()
	if err := ctx.Err(); err != nil {
		return req.ActionUnspecified, status.FromContextError(err).Err()
	}
	connected, err := c.connection(ctx)
	if err != nil {
		return req.ActionUnspecified, err
	}
	return connected.GetDisposition(ctx, r)
}

// connection shares one bounded dial across both CF-owned RPCs. Callers retain
// their original total deadline while waiting for the connection.
func (c *retryingClient) connection(ctx context.Context) (Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, status.Error(codes.Unavailable, "cf enforcement: client closed")
	}
	connected := c.client
	if connected != nil {
		c.mu.Unlock()
		return connected, nil
	}
	if c.closedCh == nil {
		c.closedCh = make(chan struct{})
	}
	if c.attempt == nil {
		dialCtx, stop := context.WithTimeout(context.Background(), timeoutOrDefault(c.config.Timeout))
		c.attempt = &dialAttempt{done: make(chan struct{}), cancel: stop}
		go c.connect(dialCtx, c.attempt)
	}
	attempt, closedCh := c.attempt, c.closedCh
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	case <-closedCh:
		return nil, status.Error(codes.Unavailable, "cf enforcement: client closed")
	case <-attempt.done:
	}
	// Cancellation wins even if the shared dial completed at the same instant.
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	if attempt.err != nil {
		code := codes.Unavailable
		if errors.Is(attempt.err, context.Canceled) || status.Code(attempt.err) == codes.Canceled {
			code = codes.Canceled
		}
		if errors.Is(attempt.err, context.DeadlineExceeded) || status.Code(attempt.err) == codes.DeadlineExceeded {
			code = codes.DeadlineExceeded
		}
		return nil, status.Errorf(code, "cf enforcement: dial: %v", attempt.err)
	}
	return attempt.client, nil
}

func (c *retryingClient) connect(ctx context.Context, attempt *dialAttempt) {
	connected, err := c.dial(ctx, c.config)
	attempt.cancel()
	c.mu.Lock()
	closed := c.closed
	if closed {
		// Close may return before Dial exits. Never publish a late connection.
		err = status.Error(codes.Unavailable, "cf enforcement: client closed")
	} else if err == nil {
		c.client = connected
	}
	attempt.client, attempt.err = connected, err
	c.attempt = nil
	close(attempt.done)
	c.mu.Unlock()
	if closed && connected != nil {
		_ = connected.Close()
	}
}

func (c *retryingClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	if c.closedCh != nil {
		close(c.closedCh)
	}
	if c.attempt != nil {
		c.attempt.cancel()
	}
	connected := c.client
	c.client = nil
	c.mu.Unlock()
	if connected != nil {
		return connected.Close()
	}
	return nil
}

func interactionProtocol(protocol string) cfpb.InteractionProtocol {
	switch protocol {
	case "a2a":
		return cfpb.InteractionProtocol_INTERACTION_PROTOCOL_A2A
	case "llm":
		return cfpb.InteractionProtocol_INTERACTION_PROTOCOL_LLM
	case "mcp":
		return cfpb.InteractionProtocol_INTERACTION_PROTOCOL_MCP
	default:
		return cfpb.InteractionProtocol_INTERACTION_PROTOCOL_UNSPECIFIED
	}
}

func (c *client) GetDisposition(ctx context.Context, r Request) (req.Action, error) {
	extra, err := ValidateExtra(r.Extra)
	if err != nil {
		return req.ActionUnspecified, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if r.Direction == 0 {
		r.Direction = req.DirectionRequest
	}
	payload := &cfpb.GetDispositionPayload{
		MasId: r.MASID, SourceAgentId: r.SourceAgentID,
		DestinationId:      new(r.DestinationAgentID),
		DestinationAgentId: r.DestinationAgentID, // Keep field 3 for older CFNs.
		TraceId:            r.TraceID, SpanId: r.SpanID,
		Protocol:  interactionProtocol(r.Protocol),
		Direction: cfpb.Direction(r.Direction).Enum(),
	}
	request := &cfpb.GetDispositionRequest{Extra: extra, Payload: payload}
	logger := slog.Default().With("trace_id", r.TraceID, "span_id", r.SpanID, "mas_id", r.MASID, "source_agent_id", r.SourceAgentID, "destination_agent_id", r.DestinationAgentID)
	started := time.Now()
	deadline, _ := ctx.Deadline()
	logger.InfoContext(ctx, "CFN disposition request", "stage", "cfn.request", "rpc", "GetDisposition", "deadline", deadline, "request", logging.Protobuf(request))
	response, err := c.rpc.GetDisposition(ctx, request)
	if err != nil {
		logger.WarnContext(ctx, "CFN disposition RPC failed", "stage", "cfn.failed", "duration_ms", time.Since(started).Milliseconds(), "error_code", status.Code(err).String())
		return req.ActionUnspecified, fmt.Errorf("cf enforcement: get disposition: %w", err)
	}
	logger.InfoContext(ctx, "CFN disposition received", "stage", "cfn.response", "duration_ms", time.Since(started).Milliseconds(), "response", logging.Protobuf(response))
	switch response.GetAction() {
	case cfpb.GetDispositionResponse_ACTION_ALLOW:
		return req.ActionAllow, nil
	case cfpb.GetDispositionResponse_ACTION_BLOCK:
		return req.ActionBlock, nil
	case cfpb.GetDispositionResponse_ACTION_MODIFY:
		return req.ActionModify, nil
	case cfpb.GetDispositionResponse_ACTION_INJECT:
		return req.ActionInject, nil
	default:
		return req.ActionUnspecified, fmt.Errorf("%w: %d", ErrUnsupportedAction, response.GetAction())
	}
}
func (c *client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// ConfigFromEnv shares CF transport and authentication settings between
// disposition requests and direct audit delivery. Runtime startup requires an address.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{Address: strings.TrimSpace(getenv("CF_ENFORCEMENT_ADDRESS")), Timeout: 2 * time.Second}
	if raw := strings.TrimSpace(getenv("CF_ENFORCEMENT_TIMEOUT")); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 {
			return Config{}, fmt.Errorf("invalid CF_ENFORCEMENT_TIMEOUT")
		}
		c.Timeout = value
	}
	if raw := strings.TrimSpace(getenv("CF_ENFORCEMENT_ALLOW_PLAINTEXT")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("invalid CF_ENFORCEMENT_ALLOW_PLAINTEXT")
		}
		c.AllowPlaintext = value
	}
	var err error
	c.tlsFiles, err = tlsFilesFromEnv(getenv, c.AllowPlaintext)
	if err != nil {
		return Config{}, err
	}
	return c, nil
}
