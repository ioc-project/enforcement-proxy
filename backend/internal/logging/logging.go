// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package logging configures proxy console and JSON logs.
package logging

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"

	"github.com/lmittmann/tint"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func New(w io.Writer, format, level string, noColor bool) (*slog.Logger, error) {
	var severity slog.Level
	if level == "" {
		level = "info"
	}
	if err := severity.UnmarshalText([]byte(level)); err != nil {
		return nil, fmt.Errorf("LOG_LEVEL: %w", err)
	}
	var handler slog.Handler
	switch format {
	case "", "console":
		handler = tint.NewTextHandler(w, &tint.Options{Level: severity, NoColor: noColor, TimeFormat: "15:04:05.000", ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if noColor {
				return a
			}
			switch a.Key {
			case "outcome":
				switch a.Value.String() {
				case "ALLOW":
					return tint.Attr(10, a)
				case "DENY":
					return tint.Attr(9, a)
				case "DEGRADED", "UNSUPPORTED", "CANCELED":
					return tint.Attr(11, a)
				}
			case "stage":
				return tint.Attr(14, a)
			}
			return a
		}})
	case "json":
		handler = slog.NewJSONHandler(w, &slog.HandlerOptions{Level: severity})
	default:
		return nil, fmt.Errorf("LOG_FORMAT must be console or json")
	}
	return slog.New(handler).With("component", "enforcement-proxy"), nil
}

func FromEnv(w io.Writer, getenv func(string) string) (*slog.Logger, error) {
	return New(w, getenv("LOG_FORMAT"), getenv("LOG_LEVEL"), getenv("NO_COLOR") != "")
}

// Protobuf preserves the published wire fields, including defaults, as nested
// JSON in structured logs. The caller must restrict this to reference-only RPCs.
func Protobuf(message proto.Message) any {
	data, err := (protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}).Marshal(message)
	if err != nil {
		return slog.GroupValue(slog.String("serialization_error", err.Error()))
	}
	return json.RawMessage(data)
}
