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
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"time"
)

var ErrUnsupportedAction = errors.New("cf enforcement: unsupported disposition action")

type Request struct{ MASID, SourceAgentID, DestinationAgentID, TraceID string }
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
func (c *client) GetDisposition(ctx context.Context, r Request) (req.Action, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	response, err := c.rpc.GetDisposition(ctx, &cfpb.GetDispositionRequest{Payload: &cfpb.GetDispositionPayload{MasId: r.MASID, SourceAgentId: r.SourceAgentID, DestinationAgentId: r.DestinationAgentID, TraceId: r.TraceID}})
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
