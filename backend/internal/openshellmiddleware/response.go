// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshellmiddleware

import (
	"io"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

// Evaluate observes the real upstream response and always passes valid response
// units unchanged. It makes no authorization decision and cannot undo execution.
func (h *Handler) Evaluate(stream pb.HttpResponsePreReturn_EvaluateServer) (resultErr error) {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	head := first.GetPreflight()
	if head == nil || head.StatusCode < 100 || head.StatusCode > 599 || len(head.GetConfig().GetFields()) != 0 {
		return status.Error(codes.InvalidArgument, "expected valid response preflight")
	}
	_, err = h.sandbox(stream.Context(), head.Context)
	if err != nil {
		return err
	}
	p, linked := h.take(head.Context.SandboxId, head.Context.RequestId)
	skip := &pb.HttpResponseEventResult{Result: &pb.HttpResponseEventResult_PreflightResult{PreflightResult: &pb.HttpResponsePreflightResult{Action: &pb.HttpResponsePreflightResult_Skip{Skip: &pb.HttpResponsePreflightSkip{}}}}}
	if !linked {
		return stream.Send(skip)
	}
	if head.Target == nil || head.Target.Scheme != p.context.Scheme || head.Target.Host != p.context.Host || head.Target.Port != p.context.Port || head.Target.Method != p.context.Method || head.Target.Path != p.context.Path {
		h.responseDiagnostics.add(responseTargetMismatch)
		return status.Error(codes.InvalidArgument, "response target differs from authorized target")
	}
	if p.control {
		h.responseDiagnostics.add(responseControlSkip)
		return stream.Send(skip)
	}
	select {
	case h.responseSlots <- struct{}{}:
		defer func() { <-h.responseSlots }()
	default:
		h.responseDiagnostics.add(responseCapacityFull)
		return stream.Send(skip)
	}
	mode := pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_HEADERS_ONLY
	for _, permitted := range head.PermittedBodyModes {
		if permitted == pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES && head.MaxPayloadBytes > 0 {
			mode = permitted
			break
		}
	}
	var body []byte
	var observedBytes int64
	var sequence uint64
	bodyObserved, eos, trailers, complete := false, false, false, false
	terminal := "not_reported"
	defer func() {
		if resultErr != nil {
			terminal = "stream_error"
			complete = false
		}
		ended := time.Now()
		r := p.record
		r.ID, r.RecordedAt = uuid.NewString(), ended
		r.MiddlewareAuthorization = nil
		r.SubmittedForm = req.CapturedForm{ContentType: r.SubmittedForm.ContentType}
		r.ReturnedDisposition = req.ActionUnspecified
		r.AppliedOutcome = req.OutcomeUnspecified
		r.UpstreamInvocation = req.UpstreamUnspecified
		r.DegradationReason = ""
		response := &req.MiddlewareResponseObservation{Context: p.context, AuthorizationRecordID: p.record.ID, StartedAt: p.started, CompletedAt: ended, LatencyMs: ended.Sub(p.started).Milliseconds(), StatusCode: head.StatusCode, Terminal: terminal, BodyObserved: bodyObserved, StreamComplete: complete}
		if bodyObserved {
			contentType, _ := header(head.Headers, "content-type")
			capture := h.core.Capture.CaptureObserved(contentType, body, observedBytes, !eos || int64(len(body)) < observedBytes)
			response.ResponseForm = &capture
		}
		r.MiddlewareResponseObservation = response
		h.record(stream.Context(), r)
	}()
	if err = stream.Send(&pb.HttpResponseEventResult{Result: &pb.HttpResponseEventResult_PreflightResult{PreflightResult: &pb.HttpResponsePreflightResult{Action: &pb.HttpResponsePreflightResult_Inspect{Inspect: &pb.HttpResponsePreflightInspect{BodyMode: mode}}}}}); err != nil {
		return err
	}
	for {
		event, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch value := event.Event.(type) {
		case *pb.HttpResponseEvent_Body:
			unit := value.Body
			if unit == nil || unit.Payload == nil || mode != pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES || eos || unit.Sequence != sequence+1 || len(unit.GetData()) > min(64<<10, int(head.MaxPayloadBytes), h.maxBody) {
				return status.Error(codes.InvalidArgument, "invalid response body sequence")
			}
			sequence, bodyObserved, eos = unit.Sequence, true, unit.EndOfStream
			observedBytes += int64(len(unit.GetData()))
			if remaining := h.core.Capture.MaxBytes - len(body); remaining > 0 {
				body = append(body, unit.GetData()[:min(len(unit.GetData()), remaining)]...)
			}
			if err := stream.Send(&pb.HttpResponseEventResult{Result: &pb.HttpResponseEventResult_BodyResult{BodyResult: &pb.HttpResponseBodyResult{Sequence: sequence, Action: &pb.HttpResponseBodyResult_PassThrough{PassThrough: &pb.HttpResponseBodyPassThrough{}}}}}); err != nil {
				return err
			}
		case *pb.HttpResponseEvent_Trailers:
			if !eos || trailers || value.Trailers == nil {
				return status.Error(codes.InvalidArgument, "invalid response trailers")
			}
			trailers = true
			if err := stream.Send(&pb.HttpResponseEventResult{Result: &pb.HttpResponseEventResult_TrailersResult{TrailersResult: &pb.HttpResponseTrailersResult{}}}); err != nil {
				return err
			}
		case *pb.HttpResponseEvent_SessionEnd:
			if value.SessionEnd == nil {
				return status.Error(codes.InvalidArgument, "invalid terminal response event")
			}
			terminal = value.SessionEnd.Reason.String()
			complete = value.SessionEnd.Reason == pb.MiddlewareSessionEndReason_MIDDLEWARE_SESSION_END_REASON_NORMAL && eos
			return nil
		default:
			return status.Error(codes.InvalidArgument, "invalid response event order")
		}
	}
}
