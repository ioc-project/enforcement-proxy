// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"fmt"
	"os"
	"syscall"
)

func entrypoint(args []string) (string, []string) {
	if len(args) > 0 && args[0] == "istio-iptables" {
		path := "/usr/local/bin/pilot-agent"
		return path, append([]string{path}, args...)
	}
	path := "/etc/sidecar/guard-tools/ioc-node-guard"
	return path, append([]string{path, "supervise", "/usr/local/bin/pilot-agent"}, args...)
}
func main() {
	path, args := entrypoint(os.Args[1:])
	if err := syscall.Exec(path, args, os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "qualified proxy entrypoint unavailable")
		os.Exit(1)
	}
}
