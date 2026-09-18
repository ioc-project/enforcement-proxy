//go:build slim

package slim

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	slim "github.com/agntcy/slim-bindings-go"
	"github.com/agntcy/slim-bindings-go/slimrpc"

	adapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	mcpadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge/mcp"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
)

// MCP uses native JSON-RPC SLIM messages, not SLIMRPC service/method framing.
func newMCPServer(app, egress *slim.App, destination *slim.Name, config adapter.Config, core mediation.Service) *authenticatedServer {
	server := &authenticatedServer{app: app, source: config.Route.Source, timeout: config.RequestTimeout, maxBytes: config.Runtime.MaxMediatedBodyBytes, requireMLS: config.RequireMLS}
	server.handleSession = func(ctx context.Context, session *slim.Session) {
		id, err := session.SessionId()
		if err != nil {
			return
		}
		peer := &nativeMCPPeer{app: egress, destination: destination, requireMLS: config.RequireMLS, maxBytes: server.maxBytes}
		defer peer.Close()
		mediator := &mcpadapter.Session{Mediation: core, Peer: peer, Route: config.Route, SessionID: strconv.FormatUint(uint64(id), 10), Correlate: correlate, MaxBodyBytes: server.maxBytes, Timeout: server.timeout}
		poll := 100 * time.Millisecond
		idle := time.Now().Add(server.timeout)
		for ctx.Err() == nil && time.Now().Before(idle) {
			message, err := session.GetMessage(&poll)
			if err != nil {
				if nativeTimeout(err) {
					continue
				}
				return
			}
			if !mcpSourceMatches(message.Context, server.source) {
				message.Destroy()
				return
			}
			// Reuse the trace carrier helper only; there is no SLIMRPC framing here.
			callCtx := slimrpc.WithMetadata(ctx, message.Context.Metadata)
			response, handleErr := mediator.Handle(callCtx, message.Payload)
			message.Destroy()
			if ctx.Err() != nil {
				return
			}
			if len(response) > 0 {
				replyCtx, cancel := context.WithTimeout(ctx, server.timeout)
				err = publishMCP(replyCtx, session, response, nil)
				cancel()
				if err != nil {
					return
				}
			}
			if handleErr != nil {
				return
			}
			idle = time.Now().Add(server.timeout)
		}
	}
	return server
}

func mcpSourceMatches(c slim.MessageContext, source string) bool {
	return c.SourceName != nil && c.Identity != "" && strings.Join(c.SourceName.Components(), "/") == source
}

// nativeMCPPeer is deliberately session-scoped and sequential. A timeout poisons
// the session: the owner closes it so a late reply cannot satisfy a later call.
type nativeMCPPeer struct {
	app         *slim.App
	destination *slim.Name
	requireMLS  bool
	maxBytes    int
	session     *slim.Session
}

func (p *nativeMCPPeer) Close() {
	if p.session == nil {
		return
	}
	if done, err := p.app.DeleteSession(p.session); err == nil {
		done.Destroy()
	}
	p.session.Destroy()
	p.session = nil
}

func (p *nativeMCPPeer) Exchange(ctx context.Context, body []byte, reply bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.session == nil {
		interval := 100 * time.Millisecond
		retries := uint32(2)
		pending, err := p.app.CreateSession(slim.SessionConfig{SessionType: slim.SessionTypePointToPoint, EnableMls: p.requireMLS, Interval: &interval, MaxRetries: &retries, Metadata: map[string]string{}}, p.destination)
		if err != nil {
			return nil, err
		}
		p.session = pending.Session
		err = waitMCP(ctx, pending.Completion)
		pending.Completion.Destroy()
		if err != nil {
			return nil, err
		}
	}
	metadata, _ := slimrpc.MetadataFromContext(ctx)
	// Forward only trace identity, never caller-controlled routing/RPC metadata.
	trace := map[string]string{}
	for _, key := range []string{"traceparent", "tracestate"} {
		if value := metadata[key]; value != "" {
			trace[key] = value
		}
	}
	if err := publishMCP(ctx, p.session, body, &trace); err != nil {
		return nil, err
	}
	if !reply {
		return nil, nil
	}
	poll := 100 * time.Millisecond
	for ctx.Err() == nil {
		message, err := p.session.GetMessage(&poll)
		if err != nil {
			if nativeTimeout(err) {
				continue
			}
			return nil, err
		}
		if !mcpSourceMatches(message.Context, strings.Join(p.destination.Components(), "/")) {
			message.Destroy()
			return nil, fmt.Errorf("unexpected MCP upstream identity")
		}
		if len(message.Payload) > p.maxBytes {
			message.Destroy()
			return nil, fmt.Errorf("MCP upstream response exceeds limit")
		}
		response := append([]byte(nil), message.Payload...)
		message.Destroy()
		return response, nil
	}
	return nil, ctx.Err()
}

func publishMCP(ctx context.Context, session *slim.Session, body []byte, metadata *map[string]string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done, err := session.Publish(body, nil, metadata)
	if err != nil {
		return err
	}
	defer done.Destroy()
	return waitMCP(ctx, done)
}

func waitMCP(ctx context.Context, handle *slim.CompletionHandle) error {
	for ctx.Err() == nil {
		err := handle.WaitFor(100 * time.Millisecond)
		if err == nil {
			return nil
		}
		if !nativeTimeout(err) {
			return err
		}
	}
	return ctx.Err()
}
