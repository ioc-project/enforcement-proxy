// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
)

func wait() error {
	public, err := base64.StdEncoding.DecodeString(os.Getenv("IOC_NODE_GUARD_PUBLIC_KEY"))
	if err != nil || len(public) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid node public key")
	}
	artifact, err := selfSHA256()
	if err != nil {
		return err
	}
	inode, err := nodeguard.NetNSInode("/proc/self/ns/net")
	if err != nil {
		return err
	}
	for attempts := 0; attempts < 90; attempts++ {
		token, err := os.ReadFile("/run/ioc-node-guard/receipt")
		if err == nil {
			r, err := nodeguard.Decode(strings.TrimSpace(string(token)), public)
			if err == nil && r.GuardSHA256 == artifact && r.PodUID == os.Getenv("POD_UID") && r.Namespace == os.Getenv("POD_NAMESPACE") && r.Node == os.Getenv("POD_NODE") && r.Generation == os.Getenv("POD_GENERATION") && r.NetNS == inode && r.Policy.Mode == os.Getenv("IOC_NODE_GUARD_MODE") {
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("node containment proof unavailable; application remains stopped")
}
func selfSHA256() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}
