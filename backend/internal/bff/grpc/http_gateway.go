// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"net/http"
)

// HTTPGateway preserves encoded segment boundaries while decoding single-field
// captures once. In particular, opaque IDs may contain '/' or literal '%2F'.
type HTTPGateway struct{ *runtime.ServeMux }

func NewHTTPGateway() *HTTPGateway {
	return &HTTPGateway{runtime.NewServeMux(runtime.WithUnescapingMode(runtime.UnescapingModeAllExceptReserved))}
}

func (g *HTTPGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// RawPath can be empty for canonically escaped '%' values. Supplying the
	// escaped path consistently prevents the gateway from decoding those twice.
	request := r.Clone(r.Context())
	request.URL.RawPath = r.URL.EscapedPath()
	g.ServeMux.ServeHTTP(w, request)
}
