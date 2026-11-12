// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditdelivery_test

import (
	auditdelivery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
)

func TestPermanentCFNAuditErrorsDoNotHoldQueue(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.PermissionDenied, codes.Unauthenticated, codes.Canceled, codes.Unimplemented, codes.FailedPrecondition} {
		if !auditdelivery.IsPermanentError(status.Error(code, "permanent")) {
			t.Errorf("%s must be permanent", code)
		}
	}
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.Unknown} {
		if auditdelivery.IsPermanentError(status.Error(code, "transient")) {
			t.Errorf("%s must retry", code)
		}
	}
}
