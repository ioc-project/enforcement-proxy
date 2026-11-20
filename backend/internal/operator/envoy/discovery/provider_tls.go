// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package discovery

import (
	"context"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	appsv1 "k8s.io/api/apps/v1"
)

func (r *Discovery) ProviderTLS(ctx context.Context, dep *appsv1.Deployment) ([]contract.ProviderTLS, error) {
	settings, err := r.Settings(ctx, dep)
	if err != nil {
		return nil, err
	}
	return contract.ParseProviderTLS(dep.Spec.Template.Annotations[contract.ProviderTLSAnnotation], settings)
}
