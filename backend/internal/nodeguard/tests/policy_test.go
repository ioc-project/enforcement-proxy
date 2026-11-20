// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package nodeguard_test

import (
	"crypto/ed25519"
	"crypto/rand"
	nodeguard "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"strings"
	"testing"
)

func TestKernelFenceHasNoDirectApplicationExit(t *testing.T) {
	for _, mode := range []string{"envoy", "shadi-ipc"} {
		for _, ipv6 := range []bool{false, true} {
			p := nodeguard.Policy{Mode: mode, DNS: []string{"10.96.0.10", "fd00::a"}, Inbound: nil}
			if mode == "shadi-ipc" {
				p.Inbound = []uint16{5187}
			}
			rules, err := p.Rules(ipv6)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{":IOC_GUARD_OUT -", ":IOC_GUARD_IN -", "-A IOC_GUARD_OUT -j DROP", "-A IOC_GUARD_IN -j DROP", "--ctdir REPLY", "-I OUTPUT 1 -j IOC_GUARD_OUT", "-I INPUT 1 -j IOC_GUARD_IN"} {
				if !strings.Contains(rules, want) {
					t.Errorf("%s/%v missing %s", mode, ipv6, want)
				}
			}
			if strings.Contains(rules, "-A IOC_GUARD_OUT -o lo -j ACCEPT") {
				t.Fatal("application loopback unconfined")
			}
			if mode == "shadi-ipc" && (strings.Contains(rules, "--dport 53") || strings.Contains(rules, "--dport 15001")) {
				t.Fatal("IPC-only app has network initiation grant")
			}
			loopback := "127.0.0.1/32"
			if ipv6 {
				loopback = "::1/128"
			}
			if mode == "envoy" && !strings.Contains(rules, "-d "+loopback+" -p tcp -m tcp --dport 15001 -j IOC_GUARD_READY") {
				t.Fatal("transparent proxy path missing")
			}
			for _, line := range strings.Split(rules, "\n") {
				if mode == "envoy" && strings.HasPrefix(line, "-A IOC_GUARD_OUT ") && (strings.Contains(line, "--dport 15000") || strings.Contains(line, "--dport 15020")) {
					t.Fatal("proxy administrative exit")
				}
			}
		}
	}
}

func TestPolicyRejectsAmbiguousOrUnboundedExceptions(t *testing.T) {
	for _, p := range []nodeguard.Policy{{Mode: "unknown"}, {Mode: "envoy", DNS: []string{"0.0.0.0/0"}}, {Mode: "envoy", DNS: []string{"127.0.0.1"}}, {Mode: "envoy", DNS: []string{"::1"}}, {Mode: "envoy", Inbound: []uint16{15000}}, {Mode: "shadi-ipc", Inbound: []uint16{0}}} {
		if _, err := p.Rules(false); err == nil {
			t.Errorf("accepted unsafe policy %+v", p)
		}
	}
}

func TestReceiptBindsSignatureAndPhysicalInstance(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	r := nodeguard.Receipt{GuardSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Version: 1, PodUID: "pod-1", Namespace: "team", Node: "node-1", Generation: "generation-1", NetNS: 42, Policy: nodeguard.Policy{Mode: "envoy", DNS: []string{"10.96.0.10"}}}
	token, err := nodeguard.Sign(r, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeguard.Verify(token, pub, r); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*nodeguard.Receipt){func(r *nodeguard.Receipt) { r.PodUID = "pod-2" }, func(r *nodeguard.Receipt) { r.Namespace = "other" }, func(r *nodeguard.Receipt) { r.Node = "other" }, func(r *nodeguard.Receipt) { r.Generation = "other" }, func(r *nodeguard.Receipt) { r.NetNS++ }, func(r *nodeguard.Receipt) { r.Policy.Mode = "shadi-ipc" }} {
		other := r
		mutate(&other)
		if nodeguard.Verify(token, pub, other) == nil {
			t.Fatal("receipt substitution accepted")
		}
	}
	_, wrong, _ := ed25519.GenerateKey(rand.Reader)
	if nodeguard.Verify(token, wrong.Public().(ed25519.PublicKey), r) == nil {
		t.Fatal("untrusted signer accepted")
	}
	if nodeguard.Verify(token+"x", pub, r) == nil {
		t.Fatal("tampered receipt accepted")
	}
}

func TestKernelCheckRejectsPrecedingOrMutatedFirewallRules(t *testing.T) {
	p := nodeguard.Policy{Mode: "envoy"}
	rules, err := p.Rules(false)
	if err != nil {
		t.Fatal(err)
	}
	saved := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(rules, "-I INPUT 1", "-A INPUT"), "-I OUTPUT 1", "-A OUTPUT"), "-I FORWARD 1", "-A FORWARD")
	if err := nodeguard.MatchRules(saved, p, false); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(saved, "-A OUTPUT -j", "-A OUTPUT -j ACCEPT\n-A OUTPUT -j", 1), strings.Replace(saved, "-A IOC_GUARD_OUT -j DROP", "-A IOC_GUARD_OUT -j ACCEPT", 1), saved + "-A OUTPUT -j IOC_GUARD_OUT\n"} {
		if nodeguard.MatchRules(bad, p, false) == nil {
			t.Fatal("unsafe kernel state accepted")
		}
	}
}

func TestKernelCheckPreservesPerChainOrderButAllowsSaveChainOrdering(t *testing.T) {
	p := nodeguard.Policy{Mode: "envoy"}
	rules, _ := p.Rules(false)
	saved := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(rules, "-I INPUT 1", "-A INPUT"), "-I OUTPUT 1", "-A OUTPUT"), "-I FORWARD 1", "-A FORWARD")
	var in, out, other []string
	for _, line := range strings.Split(saved, "\n") {
		if strings.HasPrefix(line, "-A IOC_GUARD_IN ") {
			in = append(in, line)
		} else if strings.HasPrefix(line, "-A IOC_GUARD_OUT ") {
			out = append(out, line)
		} else {
			other = append(other, line)
		}
	}
	ordered := strings.Join(append(append(other, in...), out...), "\n")
	if err := nodeguard.MatchRules(ordered, p, false); err != nil {
		t.Fatal(err)
	}
	out[0], out[len(out)-1] = out[len(out)-1], out[0]
	if nodeguard.MatchRules(strings.Join(append(append(other, in...), out...), "\n"), p, false) == nil {
		t.Fatal("rule reordering accepted")
	}
}

func TestDNSRulesMatchKernelCanonicalOrdering(t *testing.T) {
	for _, ipv6 := range []bool{false, true} {
		p := nodeguard.Policy{Mode: "envoy", DNS: []string{"10.96.0.10", "fd00::a"}}
		raw, err := p.Rules(ipv6)
		if err != nil {
			t.Fatal(err)
		}
		raw = strings.NewReplacer("-I INPUT 1", "-A INPUT", "-I OUTPUT 1", "-A OUTPUT", "-I FORWARD 1", "-A FORWARD").Replace(raw)
		raw = strings.ReplaceAll(raw, "-p udp -d 10.96.0.10/32", "-d 10.96.0.10/32 -p udp")
		raw = strings.ReplaceAll(raw, "-p udp -d fd00::a/128", "-d fd00::a/128 -p udp")
		if err := nodeguard.MatchRules(raw, p, ipv6); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIstioRewrittenProbesDoNotGrantApplicationAdministrativeAccess(t *testing.T) {
	for _, ipv6 := range []bool{false, true} {
		rules, err := (nodeguard.Policy{Mode: "envoy"}).Rules(ipv6)
		if err != nil {
			t.Fatal(err)
		}
		probe := strings.Index(rules, "-A IOC_GUARD_IN -p tcp -m tcp --dport 15020 -j ACCEPT\n")
		inboundDrop := strings.Index(rules, "-A IOC_GUARD_IN -j DROP\n")
		if probe < 0 || inboundDrop < probe {
			t.Fatalf("IPv6=%v: kubelet cannot reach rewritten Istio probes", ipv6)
		}
		if strings.Contains(rules, "-A IOC_GUARD_IN -p tcp -m tcp --dport 15000 -j ACCEPT") {
			t.Fatal("Envoy admin became externally reachable")
		}
		for _, line := range strings.Split(rules, "\n") {
			if strings.HasPrefix(line, "-A IOC_GUARD_OUT ") && (strings.Contains(line, "--dport 15020") || strings.Contains(line, "--dport 15000")) {
				t.Fatal("probe ingress introduced application access to an administrative endpoint")
			}
		}
		reserved := strings.Index(rules, "-A IOC_GUARD_OUT -p tcp -m tcp --sport 15000:15090 -j DROP")
		reply := strings.Index(rules, "-A IOC_GUARD_OUT -m conntrack --ctstate ESTABLISHED --ctdir REPLY -j ACCEPT")
		if reserved < 0 || reply < reserved {
			t.Fatal("application can impersonate the Istio probe server")
		}
	}
}
