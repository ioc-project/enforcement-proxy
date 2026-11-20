// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func NetNSInode(path string) (uint64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ino == 0 {
		return 0, fmt.Errorf("network namespace inode unavailable")
	}
	return stat.Ino, nil
}

// Kernel enters only the network namespace, retaining the node-owned mount
// namespace, binaries and xtables lock. CNI operations precede sandbox release.
type Kernel struct{ NetNS string }

func (k Kernel) run(ctx context.Context, input, program string, args ...string) (string, error) {
	argv := append([]string{"--net=" + k.NetNS, "--", program}, args...)
	cmd := exec.CommandContext(ctx, "nsenter", argv...)
	if k.NetNS == "" {
		cmd = exec.CommandContext(ctx, program, args...)
	}
	cmd.Stdin = strings.NewReader(input)
	body, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("node guard kernel operation failed: %s: %w", program, err)
	}
	return string(body), nil
}
func (k Kernel) Install(ctx context.Context, p Policy) error {
	// TCP Fast Open can deliver SYN payload to a counterfeit listener before
	// its UID-filtered SYN-ACK. Applications cannot restore this netns sysctl.
	if _, err := k.run(ctx, "0\n", "tee", "/proc/sys/net/ipv4/tcp_fastopen"); err != nil {
		return err
	}
	for _, ipv6 := range []bool{false, true} {
		rules, err := p.Rules(ipv6)
		if err != nil {
			return err
		}
		save := "iptables-save"
		if ipv6 {
			save = "ip6tables-save"
		}
		existing, err := k.run(ctx, "", save, "-t", "filter")
		if err != nil {
			return err
		}
		if MatchRules(existing, p, ipv6) == nil {
			continue
		}
		if strings.Contains(existing, "IOC_GUARD_") {
			return fmt.Errorf("existing guard requires administrative repair")
		}
		tool := "iptables-restore"
		if ipv6 {
			tool = "ip6tables-restore"
		}
		if _, err = k.run(ctx, rules, tool, "--wait", "5", "--noflush"); err != nil {
			return err
		}
	}
	if err := k.Check(ctx, p); err != nil {
		return err
	}
	return k.SetGate(ctx, false)
}
func (k Kernel) Check(ctx context.Context, p Policy) error {
	fastOpen, err := k.run(ctx, "", "cat", "/proc/sys/net/ipv4/tcp_fastopen")
	if err != nil {
		return err
	}
	if strings.TrimSpace(fastOpen) != "0" {
		return fmt.Errorf("guarded namespace TCP Fast Open is enabled")
	}
	for _, ipv6 := range []bool{false, true} {
		tool := "iptables-save"
		if ipv6 {
			tool = "ip6tables-save"
		}
		actual, err := k.run(ctx, "", tool, "-t", "filter")
		if err != nil {
			return err
		}
		if err := MatchRules(actual, p, ipv6); err != nil {
			return err
		}
	}
	return nil
}

// MatchRules rejects changed chains, duplicate hooks and a hook preceded by an
// accepting rule. Extra administrator-managed chains may follow our first hook.
func MatchRules(actual string, p Policy, ipv6 bool) error {
	expected, err := p.Rules(ipv6)
	if err != nil {
		return err
	}

	own := func(raw, chain string) string {
		var lines []string
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "-A "+chain+" ") {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n")
	}
	for _, chain := range []string{"IOC_GUARD_IN", "IOC_GUARD_OUT", "IOC_GUARD_FORWARD"} {
		if own(actual, chain) != own(expected, chain) {
			return fmt.Errorf("node guard chain %s differs", chain)
		}
	}

	gate := own(actual, "IOC_GUARD_READY")
	if gate != "-A IOC_GUARD_READY -j DROP" && gate != "-A IOC_GUARD_READY -j ACCEPT" {
		return fmt.Errorf("invalid process-start gate")
	}
	for _, chain := range []string{"INPUT", "OUTPUT", "FORWARD"} {
		suffix := "IN"
		if chain == "FORWARD" {
			suffix = "FORWARD"
		}
		if chain == "OUTPUT" {
			suffix = "OUT"
		}
		hook := "-A " + chain + " -j IOC_GUARD_" + suffix
		first, counts := "", 0
		for _, line := range strings.Split(actual, "\n") {
			if strings.HasPrefix(line, "-A "+chain+" ") && first == "" {
				first = line
			}
			if strings.Contains(line, "-j IOC_GUARD_"+suffix) {
				counts++
			}
		}
		if first != hook || counts != 1 {
			return fmt.Errorf("node guard must own the first and only hook")
		}
	}
	return nil
}

// SetGate is used only by the trusted supervisor helper. A failed transition
// closes both families before returning; no missing rule defaults to forwarding.
func (k Kernel) SetGate(ctx context.Context, open bool) error {
	action := "DROP"
	if open {
		action = "ACCEPT"
	}
	for _, tool := range []string{"iptables-restore", "ip6tables-restore"} {
		rules := "*filter\n-F IOC_GUARD_READY\n-A IOC_GUARD_READY -j " + action + "\nCOMMIT\n"
		if _, err := k.run(ctx, rules, tool, "--wait", "5", "--noflush"); err != nil {
			if open {
				_ = k.SetGate(ctx, false)
			}
			return err
		}
	}
	return nil
}

func (k Kernel) GateOpen(ctx context.Context) error {
	for _, tool := range []string{"iptables-save", "ip6tables-save"} {
		raw, err := k.run(ctx, "", tool, "-t", "filter")
		if err != nil {
			return err
		}
		var rules []string
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "-A IOC_GUARD_READY ") {
				rules = append(rules, line)
			}
		}
		if len(rules) != 1 || rules[0] != "-A IOC_GUARD_READY -j ACCEPT" {
			return fmt.Errorf("protected proxy kernel gate is closed")
		}
	}
	return nil
}
