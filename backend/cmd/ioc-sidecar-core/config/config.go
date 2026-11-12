// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package config parses the Envoy plugin_config without requiring an Envoy host.
package config

import (
	"errors"

	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
)

func Parse(any *anypb.Any) (envoy.PluginReference, error) {
	if any == nil {
		return envoy.PluginReference{}, errors.New("sidecar: missing plugin config")
	}
	var value wrapperspb.StringValue
	if err := any.UnmarshalTo(&value); err == nil {
		return envoy.ParsePluginReference([]byte(value.Value))
	}
	return envoy.ParsePluginReference(any.Value)
}
