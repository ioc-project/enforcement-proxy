// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"errors"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/settings"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type SettingsServer struct {
	api.UnimplementedSettingsServiceServer
	store *settings.Store
}

func NewSettingsServer(store *settings.Store) *SettingsServer {
	return &SettingsServer{store: store}
}

func (s *SettingsServer) GetSettings(context.Context, *api.GetSettingsRequest) (*api.GetSettingsResponse, error) {
	return &api.GetSettingsResponse{Settings: &api.Settings{AuditPersistenceMode: s.store.Mode()}}, nil
}

func (s *SettingsServer) UpdateSettings(ctx context.Context, in *api.UpdateSettingsRequest) (*api.UpdateSettingsResponse, error) {
	if in == nil || in.AuditPersistenceMode == nil {
		return nil, status.Error(codes.InvalidArgument, "audit_persistence_mode is required")
	}
	mode := in.GetAuditPersistenceMode()
	if err := s.store.Update(ctx, mode); err != nil {
		if ctx.Err() != nil {
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		if errors.Is(err, req.ErrStorageUnavailable) {
			return nil, storageError(ctx, err)
		}
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	return &api.UpdateSettingsResponse{Settings: &api.Settings{AuditPersistenceMode: mode}}, nil
}
