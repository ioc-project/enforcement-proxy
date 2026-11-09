// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package bff

import req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"

// AuditFlowService reads correlated proxy evidence, independent of CF/OXP.
type AuditFlowService struct{ Store req.AuditFlowReader }
