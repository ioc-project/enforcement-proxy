// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"errors"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func storageError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	if errors.Is(err, req.ErrRecordConflict) {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	if errors.Is(err, req.ErrStorageUnavailable) {
		return status.Error(codes.Unavailable, req.ErrStorageUnavailable.Error())
	}
	return status.Error(codes.Internal, err.Error())
}
