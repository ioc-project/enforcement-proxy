// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package response_test

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type responseFixture struct {
	grpc.ServerStream
	ctx      context.Context
	events   []*pb.HttpResponseEvent
	sent     []*pb.HttpResponseEventResult
	heldOpen bool
}

func (s *responseFixture) Context() context.Context { return s.ctx }

func (s *responseFixture) Send(result *pb.HttpResponseEventResult) error {
	s.sent = append(s.sent, result)
	return nil
}

func (s *responseFixture) Recv() (*pb.HttpResponseEvent, error) {
	if len(s.events) == 0 {
		if s.heldOpen {
			return nil, errors.New("unexpected read from held-open control stream")
		}
		return nil, io.EOF
	}
	event := s.events[0]
	s.events = s.events[1:]
	return event, nil
}

func TestStreamingResponsePassesThroughAndLinks(t *testing.T) {
	h, store, key, _ := support.Fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	in := support.Request("response-id")
	if _, err := h.EvaluateHttpRequest(support.AuthContext(key), in); err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterHttpResponsePreReturnServer(server, h)
	go server.Serve(listener)
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(metadata.NewOutgoingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+support.Token(key, nil))), time.Second)
	defer cancel()
	stream, err := pb.NewHttpResponsePreReturnClient(conn).Evaluate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = stream.Send(&pb.HttpResponseEvent{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 200, MaxPayloadBytes: 4096, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES}}}}); err != nil {
		t.Fatal(err)
	}
	if result, err := stream.Recv(); err != nil || result.GetPreflightResult().GetInspect().BodyMode != pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES {
		t.Fatal(result, err)
	}
	for i, body := range []string{"first ", "secret"} {
		if err = stream.Send(&pb.HttpResponseEvent{Event: &pb.HttpResponseEvent_Body{Body: &pb.HttpResponseBodyUnit{Sequence: uint64(i + 1), Payload: &pb.HttpResponseBodyUnit_Data{Data: []byte(body)}, EndOfStream: i == 1}}}); err != nil {
			t.Fatal(err)
		}
		result, err := stream.Recv()
		if err != nil || result.GetBodyResult().GetPassThrough() == nil {
			t.Fatal(result, err)
		}
	}
	if err = stream.Send(&pb.HttpResponseEvent{Event: &pb.HttpResponseEvent_SessionEnd{SessionEnd: &pb.MiddlewareSessionEnd{Reason: pb.MiddlewareSessionEndReason_MIDDLEWARE_SESSION_END_REASON_NORMAL}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Recv(); err != io.EOF {
		t.Fatal(err)
	}
	rows := store.All()
	if len(rows) != 2 {
		t.Fatal(len(rows))
	}
	if rows[0].Direction == nil || *rows[0].Direction != req.DirectionRequest || rows[1].Direction == nil || *rows[1].Direction != req.DirectionResponse {
		t.Fatalf("wrong middleware request/response directions: %v, %v", rows[0].Direction, rows[1].Direction)
	}
	response := rows[1].MiddlewareResponseObservation
	if response == nil || response.AuthorizationRecordID != rows[0].ID || !response.StreamComplete || !response.BodyObserved || string(response.ResponseForm.Body) != "first [REDACTED]" || response.StatusCode != 200 {
		t.Fatalf("incorrect response %+v", response)
	}
	if _, err := auditcodec.Validate(rows[1]); err != nil {
		t.Fatal(err)
	}
}
