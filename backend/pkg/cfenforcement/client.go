// Package cfenforcement adapts the public CF enforcement gRPC contract.
package cfenforcement

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"sync"
	"time"
)

var ErrUnsupportedAction = errors.New("cf enforcement: unsupported disposition action")

// ErrUnregisteredExtraKey reports an `extra` key the contract registry does
// not allocate. Per ADR 0031 an unregistered key is a defect, so it fails the
// submit rather than reaching CF as an untyped side channel.
var ErrUnregisteredExtraKey = errors.New("cf enforcement: unregistered extra key")

type Request struct {
	MASID, SourceAgentID, DestinationAgentID, TraceID string
	// Extra carries registered keys from the Enforcement contract's key
	// registry (ADR 0031): the transport discriminator, the item kind, SLIM
	// addressing, and the L9 episode URN. See registry.go.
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
}
type client struct {
	rpc     cfpb.EnforcementClient
	conn    *grpc.ClientConn
	timeout time.Duration
}

type retryingClient struct {
	config Config
	dial   func(context.Context, Config) (Client, error)

	mu     sync.Mutex
	client Client
}

func Dial(ctx context.Context, c Config) (Client, error) {
	if c.Address == "" {
		return nil, fmt.Errorf("cf enforcement: address is required")
	}
	if c.Timeout <= 0 {
		c.Timeout = 2 * time.Second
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
// Each mediation retries the dial until a connection is established.
func NewRetryingClient(config Config) Client {
	return &retryingClient{config: config, dial: Dial}
}

func (c *retryingClient) GetDisposition(ctx context.Context, r Request) (req.Action, error) {
	if _, err := validateExtra(r.Extra); err != nil {
		return req.ActionUnspecified, err
	}
	c.mu.Lock()
	client := c.client
	if client == nil {
		var err error
		client, err = c.dial(ctx, c.config)
		if err != nil {
			c.mu.Unlock()
			return req.ActionUnspecified, status.Errorf(codes.Unavailable, "cf enforcement unavailable: %v", err)
		}
		c.client = client
	}
	c.mu.Unlock()
	return client.GetDisposition(ctx, r)
}

func (c *retryingClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return nil
	}
	err := c.client.Close()
	c.client = nil
	return err
}

func (c *client) GetDisposition(ctx context.Context, r Request) (req.Action, error) {
	extra, err := validateExtra(r.Extra)
	if err != nil {
		return req.ActionUnspecified, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	response, err := c.rpc.GetDisposition(ctx, &cfpb.GetDispositionRequest{Extra: extra, Payload: &cfpb.GetDispositionPayload{MasId: r.MASID, SourceAgentId: r.SourceAgentID, DestinationAgentId: r.DestinationAgentID, TraceId: r.TraceID}})
	if err != nil {
		return req.ActionUnspecified, fmt.Errorf("cf enforcement: get disposition: %w", err)
	}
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
