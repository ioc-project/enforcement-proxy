// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package nodeguard implements a process-independent firewall installed by the
// trusted node CNI before sandbox creation completes. It holds no business data.
package nodeguard

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"
)

const (
	ModeAnnotation       = "ioc.cisco.com/node-guard"
	ReceiptAnnotation    = "ioc.cisco.com/node-guard-receipt"
	GenerationAnnotation = "ioc.cisco.com/configuration-hash"
)

type Policy struct {
	Mode    string   `json:"mode"`
	DNS     []string `json:"dns,omitempty"`
	Inbound []uint16 `json:"inbound,omitempty"`
}

func (p Policy) Validate() error {
	if p.Mode != "envoy" && p.Mode != "shadi-ipc" {
		return fmt.Errorf("unsupported node guard mode")
	}
	if len(p.DNS) > 32 || len(p.Inbound) > 32 {
		return fmt.Errorf("too many guard exceptions")
	}
	seen := map[string]bool{}
	for _, ip := range p.DNS {
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.Zone() != "" || addr.IsLoopback() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.Is4In6() || seen[ip] {
			return fmt.Errorf("unsafe DNS exception")
		}
		seen[ip] = true
	}
	ports := map[uint16]bool{}
	for _, port := range p.Inbound {
		if port < 1024 || port >= 15000 && port <= 15090 || ports[port] {
			return fmt.Errorf("unsafe transport listener")
		}
		ports[port] = true
	}
	if p.Mode == "envoy" && len(p.Inbound) > 0 {
		return fmt.Errorf("Envoy inbound listeners are fixed")
	}
	return nil
}

// Rules is an iptables-restore --noflush transaction. Root-owned chain names
// are reserved for this CNI; ADD must only run before applications start.
// Both families are mandatory, even when a deployment currently has only IPv4.
func (p Policy) Rules(ipv6 bool) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("*filter\n:IOC_GUARD_OUT - [0:0]\n:IOC_GUARD_IN - [0:0]\n:IOC_GUARD_READY - [0:0]\n:IOC_GUARD_FORWARD - [0:0]\n-F IOC_GUARD_FORWARD\n-A IOC_GUARD_FORWARD -j DROP\n-F IOC_GUARD_READY\n-A IOC_GUARD_READY -j DROP\n-F IOC_GUARD_OUT\n-F IOC_GUARD_IN\n")
	if ipv6 {
		// Neighbor discovery is kernel control traffic, not an application exit.
		// All untrusted processes drop NET_RAW; only link-local hop-limit 255 NDP
		// is admitted. Omitting it would break qualified IPv6 proxy connections.
		for _, kind := range []int{133, 135, 136} {
			fmt.Fprintf(&b, "-A IOC_GUARD_OUT -p ipv6-icmp -m icmp6 --icmpv6-type %d -m hl --hl-eq 255 -j ACCEPT\n", kind)
		}
	}
	uid := 1337
	if p.Mode == "shadi-ipc" {
		uid = 65532
	}
	fmt.Fprintf(&b, "-A IOC_GUARD_OUT -m owner --uid-owner %d -j ACCEPT\n", uid)
	// The local admin endpoint is not authenticated HTTP. An application may
	// bind an unprivileged reserved port before the proxy starts; never let its
	// SYN-ACK/replies counterfeit a qualified transport listener. Trusted socket
	// owners were accepted above, before this rule, in both IP families.
	if p.Mode == "envoy" {
		b.WriteString("-A IOC_GUARD_OUT -p tcp -m tcp --sport 15000:15090 -j DROP\n")
	} else {
		ports := slices.Clone(p.Inbound)
		slices.Sort(ports)
		for _, port := range ports {
			fmt.Fprintf(&b, "-A IOC_GUARD_OUT -p tcp -m tcp --sport %d -j DROP\n", port)
		}
	}
	// Only reply-direction traffic is allowed to applications. An established
	// connection mark alone would also admit new application-originated exits.
	b.WriteString("-A IOC_GUARD_OUT -m conntrack --ctstate ESTABLISHED --ctdir REPLY -j ACCEPT\n")
	if p.Mode == "envoy" {
		// OUTPUT-NAT changes the destination before this filter hook, while
		// the output interface can still be the original route's interface.
		// Pin the actual loopback destination, never any remote port 15001.
		loopback := "127.0.0.1/32"
		if ipv6 {
			loopback = "::1/128"
		}
		fmt.Fprintf(&b, "-A IOC_GUARD_OUT -d %s -p tcp -m tcp --dport 15001 -j IOC_GUARD_READY\n", loopback)
		ips := slices.Clone(p.DNS)
		slices.Sort(ips)
		for _, ip := range ips {
			addr := netip.MustParseAddr(ip)
			if addr.Is6() == ipv6 {
				bits := 32
				if ipv6 {
					bits = 128
				}
				fmt.Fprintf(&b, "-A IOC_GUARD_OUT -d %s/%d -p udp -m udp --dport 53 -j ACCEPT\n", addr.String(), bits)
			}
		}
	}
	b.WriteString("-A IOC_GUARD_OUT -j DROP\n-A IOC_GUARD_IN -i lo -j ACCEPT\n-A IOC_GUARD_IN -m conntrack --ctstate ESTABLISHED --ctdir REPLY -j ACCEPT\n")
	if ipv6 {
		for _, kind := range []int{134, 135, 136} {
			fmt.Fprintf(&b, "-A IOC_GUARD_IN -p ipv6-icmp -m icmp6 --icmpv6-type %d -m hl --hl-eq 255 -j ACCEPT\n", kind)
		}
	}
	if p.Mode == "envoy" {
		// Istio rewrites kubelet application probes to pilot-agent on 15020.
		// This inbound exception leaves application OUTPUT and reserved-port
		// reply ownership checks intact, including the probe server's identity.
		b.WriteString("-A IOC_GUARD_IN -p tcp -m tcp --dport 15006 -j IOC_GUARD_READY\n-A IOC_GUARD_IN -p tcp -m tcp --dport 15020 -j ACCEPT\n-A IOC_GUARD_IN -p tcp -m tcp --dport 15021 -j ACCEPT\n")
	} else {
		ports := slices.Clone(p.Inbound)
		slices.Sort(ports)
		for _, port := range ports {
			fmt.Fprintf(&b, "-A IOC_GUARD_IN -p tcp -m tcp --dport %d -j ACCEPT\n", port)
		}
	}
	b.WriteString("-A IOC_GUARD_IN -j DROP\n-I OUTPUT 1 -j IOC_GUARD_OUT\n-I INPUT 1 -j IOC_GUARD_IN\n-I FORWARD 1 -j IOC_GUARD_FORWARD\nCOMMIT\n")
	return b.String(), nil
}

type Receipt struct {
	GuardSHA256 string `json:"guard_sha256"`
	Version     int    `json:"version"`
	PodUID      string `json:"pod_uid"`
	Namespace   string `json:"namespace"`
	Node        string `json:"node"`
	Generation  string `json:"generation"`
	NetNS       uint64 `json:"netns"`
	Policy      Policy `json:"policy"`
}

type envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func (r Receipt) Validate() error {
	if decoded, err := hex.DecodeString(r.GuardSHA256); err != nil || len(decoded) != 32 {
		return fmt.Errorf("guard artifact checksum missing")
	}
	if r.Version != 1 || r.PodUID == "" || r.Namespace == "" || r.Node == "" || r.Generation == "" || r.NetNS == 0 {
		return fmt.Errorf("incomplete node receipt")
	}
	return r.Policy.Validate()
}
func Sign(r Receipt, k ed25519.PrivateKey) (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	if len(k) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("invalid signing key")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	token, err := json.Marshal(envelope{Payload: raw, Signature: ed25519.Sign(k, raw)})
	return base64.RawStdEncoding.EncodeToString(token), err
}
func Decode(token string, k ed25519.PublicKey) (Receipt, error) {
	var r Receipt
	if len(token) > 32768 || len(k) != ed25519.PublicKeySize {
		return r, fmt.Errorf("invalid node receipt")
	}
	raw, err := base64.RawStdEncoding.DecodeString(token)
	if err != nil {
		return r, fmt.Errorf("invalid node receipt encoding")
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil || !ed25519.Verify(k, env.Payload, env.Signature) {
		return r, fmt.Errorf("untrusted node receipt")
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&r); err != nil {
		return r, fmt.Errorf("invalid signed receipt")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return r, fmt.Errorf("invalid signed receipt suffix")
	}
	return r, r.Validate()
}
func Verify(token string, k ed25519.PublicKey, want Receipt) error {
	actual, err := Decode(token, k)
	if err != nil {
		return err
	}
	a, _ := json.Marshal(actual)
	b, _ := json.Marshal(want)
	if !bytes.Equal(a, b) {
		return fmt.Errorf("node receipt does not match physical instance")
	}
	return nil
}
