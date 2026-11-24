// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
)

func Run() int {
	var err error
	if len(os.Args) >= 2 && os.Args[1] == "rules" {
		var p nodeguard.Policy
		err = json.NewDecoder(os.Stdin).Decode(&p)
		if err == nil {
			var rules string
			rules, err = p.Rules(len(os.Args) == 3 && os.Args[2] == "ipv6")
			if err == nil {
				fmt.Print(rules)
			}
		}
	} else if len(os.Args) == 2 && os.Args[1] == "status" {
		err = nodeguard.TransportReady()
	} else if len(os.Args) == 2 && os.Args[1] == "serve" {
		err = serveGuard()
	} else if len(os.Args) >= 3 && os.Args[1] == "supervise" {
		err = supervise(os.Args[2:])
	} else if len(os.Args) == 3 && os.Args[1] == "gate" {
		err = (nodeguard.Kernel{}).SetGate(context.Background(), os.Args[2] == "open")
	} else if len(os.Args) == 2 && os.Args[1] == "wait" {
		err = wait()
	} else {
		err = runCNI()
	}
	if err != nil {
		if os.Getenv("CNI_COMMAND") != "" {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"cniVersion": "1.0.0", "code": 100, "msg": "node containment failed", "details": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		return 1
	}
	return 0
}
