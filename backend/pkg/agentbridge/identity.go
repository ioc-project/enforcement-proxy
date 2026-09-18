//go:build slim

package agentbridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
	"github.com/agntcy/slim-bindings-go/slimrpc"
	"google.golang.org/protobuf/proto"
)

// authenticatedServer implements only the supported unary SendMessage operation.
// SLIMRPC v1.4's Server discards MessageContext.SourceName and accepts non-MLS
// sessions. Read native sessions here so neither check depends on caller metadata.
// The ingress credential MUST be exclusive to the configured source and bridge;
// it authenticates a route principal, not individuals sharing that credential.
type authenticatedServer struct {
	app        *slim.App
	source     string
	handler    *a2aslimrpc.Handler
	timeout    time.Duration
	maxBytes   int
	requireMLS bool
	// Optional protocol-specific session loop. The shared listener still owns
	// admission, the concurrency bound and session teardown.
	handleSession func(context.Context, *slim.Session)
}

func (s *authenticatedServer) serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	slots := make(chan struct{}, 64)
	poll := 100 * time.Millisecond
	for ctx.Err() == nil {
		session, err := s.app.ListenForSession(&poll)
		if err != nil {
			if nativeTimeout(err) {
				continue
			}
			return fmt.Errorf("listen for authenticated SLIM session: %w", err)
		}
		config, err := session.Config()
		if err != nil {
			slog.Warn("agentbridge: reject session with unavailable configuration", "error", err)
			s.closeSession(session)
			continue
		}
		if config.SessionType != slim.SessionTypePointToPoint {
			slog.Warn("agentbridge: reject non-point-to-point session", "session_type", config.SessionType)
			s.closeSession(session)
			continue
		}
		if s.requireMLS && !config.EnableMls {
			slog.Warn("agentbridge: reject session without required MLS")
			s.closeSession(session)
			continue
		}
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				defer s.closeSession(session)
				if s.handleSession != nil {
					s.handleSession(ctx, session)
				} else {
					s.receive(ctx, session)
				}
			}()
		default:
			s.closeSession(session)
		}
	}
	return nil
}

func (s *authenticatedServer) closeSession(session *slim.Session) {
	if done, err := s.app.DeleteSession(session); err == nil {
		done.Destroy()
	}
	session.Destroy()
}

func (s *authenticatedServer) receive(ctx context.Context, session *slim.Session) {
	id, err := session.SessionId()
	if err != nil {
		return
	}
	poll := 100 * time.Millisecond
	idle := time.Now().Add(s.timeout)
	for ctx.Err() == nil && time.Now().Before(idle) {
		message, err := session.GetMessage(&poll)
		if err != nil {
			if nativeTimeout(err) {
				continue
			}
			return
		}
		// Native SLIM has verified the route credential and decrypted the MLS data.
		// Address consistency is checked separately; metadata cannot supply identity.
		if message.Context.SourceName == nil {
			slog.Warn("agentbridge: reject message without source name")
			message.Destroy()
			return
		}
		if source := strings.Join(message.Context.SourceName.Components(), "/"); source != s.source {
			slog.Warn("agentbridge: reject message from unexpected source", "source", source)
			message.Destroy()
			return
		}
		if message.Context.Identity == "" {
			slog.Warn("agentbridge: reject message without authenticated identity")
			message.Destroy()
			return
		}
		err = s.dispatch(ctx, session, id, &message)
		message.Destroy()
		if err != nil {
			return
		}
		idle = time.Now().Add(s.timeout)
	}
}

func (s *authenticatedServer) dispatch(parent context.Context, session *slim.Session, id uint32, message *slim.ReceivedMessage) error {
	metadata := message.Context.Metadata
	if len(message.Payload) == 0 && metadata["slimrpc-code"] == "0" {
		return nil
	}
	rpcID := metadata["rpc-id"]
	if rpcID == "" || metadata["slimrpc-dir"] != "req" {
		return fmt.Errorf("invalid SLIMRPC request")
	}
	code := "0"
	var payload []byte
	if metadata["service"] != "lf.a2a.v1.A2AService" || metadata["method"] != "SendMessage" {
		code, payload = "12", []byte("only SendMessage is supported")
	} else if len(message.Payload) > s.maxBytes {
		code, payload = "8", []byte("request exceeds configured body limit")
	} else {
		deadline := time.Now().Add(s.timeout)
		if raw := metadata["slimrpc-timeout"]; raw != "" {
			seconds, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || seconds > 1e11 {
				return fmt.Errorf("invalid deadline")
			}
			received := time.Unix(int64(seconds), int64((seconds-math.Floor(seconds))*1e9))
			if received.Before(deadline) {
				deadline = received
			}
		}
		ctx, cancel := context.WithDeadline(parent, deadline)
		defer cancel()
		ctx = slimrpc.WithSessionId(ctx, strconv.FormatUint(uint64(id), 10))
		ctx = slimrpc.WithMetadata(ctx, metadata)
		request := &a2apb.SendMessageRequest{}
		if err := proto.Unmarshal(message.Payload, request); err != nil {
			code, payload = "3", []byte("invalid A2A request")
		} else if ctx.Err() != nil {
			code, payload = "4", []byte("request deadline exceeded")
		} else if response, err := s.handler.SendMessage(ctx, request); err != nil {
			code, payload = "3", []byte("A2A request rejected")
		} else {
			payload, err = proto.Marshal(response)
			if err != nil {
				return err
			}
		}
	}
	reply := map[string]string{"rpc-id": rpcID}
	if code != "0" {
		reply["slimrpc-code"] = code
	}
	send := func(data []byte) error {
		kind := "msg"
		done, err := session.PublishTo(message.Context, data, &kind, &reply)
		if err != nil {
			return err
		}
		defer done.Destroy()
		return done.WaitFor(s.timeout)
	}
	if err := send(payload); err != nil {
		return err
	}
	if code != "0" {
		return nil
	}
	reply["slimrpc-code"] = "0"
	return send(nil)
}

// v1.4 uses ReceiveError for listener timeouts and Timeout for message reads.
func nativeTimeout(err error) bool {
	var timeout *slim.SlimErrorTimeout
	var receive *slim.SlimErrorReceiveError
	var session *slim.SlimErrorSessionError
	return errors.As(err, &timeout) || (errors.As(err, &session) && session.Message == "receive timeout waiting for message") || (errors.As(err, &receive) && (receive.Message == "listen_for_session timed out" || receive.Message == "get_message timed out"))
}
