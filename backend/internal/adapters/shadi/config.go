// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"io"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/configuration"
)

type Host = configuration.Host
type Route = configuration.Route
type Config = configuration.Config

func ReadConfig(r io.Reader) (Config, error) { return configuration.ReadConfig(r) }
