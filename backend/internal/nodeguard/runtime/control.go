// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
)

const controlSocket = "/etc/sidecar/guard-control/control.sock"

type ControlMessage struct {
	Action     string `json:"action"`
	Generation string `json:"generation"`
}

// ServeControl authenticates its peer through a private filesystem socket,
// mounted only in the qualified proxy and guard helper. Apps must never mount it.
// New sessions close the gate before acknowledging any proxy process start.
func ServeControl(listener net.Listener, generation string, setGate func(bool) error) error {
	if err := setGate(false); err != nil {
		return err
	}
	var mu sync.Mutex
	var epoch uint64
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer conn.Close()
			decoder := json.NewDecoder(io.LimitReader(conn, 4096))
			encoder := json.NewEncoder(conn)
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			var first ControlMessage
			if decoder.Decode(&first) != nil || first.Action != "block" || first.Generation != generation {
				return
			}
			mu.Lock()
			epoch++
			mine := epoch
			err := setGate(false)
			mu.Unlock()
			if err != nil {
				return
			}
			defer func() {
				mu.Lock()
				defer mu.Unlock()
				if mine == epoch {
					_ = setGate(false)
				}
			}()
			if encoder.Encode(map[string]bool{"ok": true}) != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Time{})
			var next ControlMessage
			if decoder.Decode(&next) != nil || next.Action != "open" || next.Generation != generation {
				return
			}
			mu.Lock()
			if mine != epoch {
				mu.Unlock()
				return
			}
			err = setGate(true)
			mu.Unlock()
			if err != nil || encoder.Encode(map[string]bool{"ok": true}) != nil {
				return
			}
			// EOF or any unexpected extra message revokes this proxy instance.
			var extra ControlMessage
			_ = decoder.Decode(&extra)
		}()
	}
}

func serveGuard() error {
	_ = os.Remove(filepath.Dir(controlSocket) + "/ready")
	if err := wait(); err != nil {
		return err
	}
	directory := filepath.Dir(controlSocket)
	if err := os.MkdirAll(directory, 0755); err != nil {
		return err
	}
	if err := os.Remove(controlSocket); err != nil && !os.IsNotExist(err) {
		return err
	}
	listener, err := net.Listen("unix", controlSocket)
	if err != nil {
		return err
	}
	defer listener.Close()
	// The volume is private to trusted containers; the proxy's nonroot UID needs
	// socket write permission but never filesystem administration capabilities.
	if err := os.Chmod(controlSocket, 0666); err != nil {
		return err
	}
	return ServeControl(listener, os.Getenv("POD_GENERATION"), func(open bool) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if !open {
			_ = os.Remove(filepath.Dir(controlSocket) + "/ready")
		}
		if err := (nodeguard.Kernel{}).SetGate(ctx, open); err != nil {
			return err
		}
		if open {
			return os.WriteFile(filepath.Dir(controlSocket)+"/ready", []byte("ready"), 0644)
		}
		return nil
	})
}
