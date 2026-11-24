// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-proxy-entrypoint/internal/entrypoint"
	"os"
	"syscall"
)

func main() {
	path, args := entrypoint.Resolve(os.Args[1:])
	if err := syscall.Exec(path, args, os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "qualified proxy entrypoint unavailable")
		os.Exit(1)
	}
}
