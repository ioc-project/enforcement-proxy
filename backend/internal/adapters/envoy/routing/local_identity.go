// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package routing

import (
	"encoding/json"
	"net/netip"
	"os"
	"strings"
)

// WorkloadIdentity is an administrator-owned mapping, never request metadata.
type WorkloadIdentity struct {
	MASID          string `json:"mas_id"`
	SourceAgentID  string `json:"source_agent_id"`
	Namespace      string `json:"namespace"`
	ServiceAccount string `json:"service_account"`
	DeploymentUID  string `json:"deployment_uid"`
}

func (w WorkloadIdentity) Valid() bool {
	return w.MASID != "" && w.SourceAgentID != "" && w.Namespace != "" && w.ServiceAccount != "" && w.DeploymentUID != ""
}

// LocalWorkloadBinding grants individual admitted Pod instances, not future replicas.
type LocalWorkloadBinding struct {
	BindingUID        string              `json:"binding_uid"`
	ConfigurationHash string              `json:"configuration_hash"`
	Identity          WorkloadIdentity    `json:"identity"`
	Pods              map[string][]string `json:"pods"`
}
type LocalIdentityReader struct{ BindingPath, UIDPath, NamespacePath, HashPath string }

// Bind rereads projected files on both peer checks, so removed approvals do not
// remain cached. Kubernetes projection propagation is not instantaneous revocation.
func (r LocalIdentityReader) Bind(peer PeerInfo) PeerInfo {
	peer.LocalWorkload = nil
	bindingRaw, err := os.ReadFile(r.BindingPath)
	if err != nil {
		return peer
	}
	uid, err := os.ReadFile(r.UIDPath)
	if err != nil {
		return peer
	}
	ns, err := os.ReadFile(r.NamespacePath)
	if err != nil {
		return peer
	}
	hash, err := os.ReadFile(r.HashPath)
	if err != nil {
		return peer
	}
	var binding LocalWorkloadBinding
	if json.Unmarshal(bindingRaw, &binding) != nil || !binding.Identity.Valid() || binding.BindingUID == "" || binding.ConfigurationHash == "" || binding.ConfigurationHash != strings.TrimSpace(string(hash)) || binding.Identity.Namespace != strings.TrimSpace(string(ns)) {
		return peer
	}
	ips := binding.Pods[strings.TrimSpace(string(uid))]
	if len(ips) == 0 {
		return peer
	}
	remote, err := netip.ParseAddrPort(peer.PhysicalRemoteAddress)
	if err != nil {
		return peer
	}
	validIPs := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		parsed, err := netip.ParseAddr(ip)
		if err != nil || parsed.IsUnspecified() || parsed.IsLoopback() {
			return peer
		}
		validIPs = append(validIPs, parsed.Unmap())
	}
	addr := remote.Addr().Unmap()
	for _, ip := range validIPs {
		if addr.IsLoopback() || addr == ip {
			copy := binding.Identity
			peer.LocalWorkload = &copy
			break
		}
	}
	return peer
}
