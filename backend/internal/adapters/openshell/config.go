// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"io"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/configuration"
)

const Version = configuration.Version
const Revision = configuration.Revision
const MaxPlatformBodyBytes = configuration.MaxPlatformBodyBytes
const Capability = configuration.Capability

type Config = configuration.Config
type Sandbox = configuration.Sandbox
type Route = configuration.Route

func ReadConfig(r io.Reader) (Config, error) { return configuration.ReadConfig(r) }
