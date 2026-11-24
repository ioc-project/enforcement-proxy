// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	guardruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard/runtime"
	"os"
)

func main() { os.Exit(guardruntime.Run()) }
