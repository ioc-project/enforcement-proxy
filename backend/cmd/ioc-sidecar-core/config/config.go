// Package config parses the Envoy plugin_config without requiring an Envoy host.
package config

import (
	"errors"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/sidecar"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func Parse(any *anypb.Any) (sidecar.PluginConfig, error) {
	if any == nil {
		return sidecar.PluginConfig{}, errors.New("sidecar: missing plugin config")
	}
	var value wrapperspb.StringValue
	if err := any.UnmarshalTo(&value); err == nil {
		return sidecar.ParsePluginConfig([]byte(value.Value))
	}
	return sidecar.ParsePluginConfig(any.Value)
}
