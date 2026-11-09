#!/bin/sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

set -eu
# tc retains the program after this init process exits. Pod/netns destruction
# releases it; an ordinary application/container restart cannot detach it.
# Install on all external interfaces (Compose gateways have several networks).
found=0
for path in /sys/class/net/*; do
    [ -e "$path/ifindex" ] || continue
    device=${path##*/}
    [ "$device" = lo ] && continue
    tc qdisc replace dev "$device" clsact
    /mcp-guard-load /mcp_ingress.o "$device"
    tc filter show dev "$device" ingress | grep -q 'direct-action'
    found=1
done
[ "$found" = 1 ] || { echo 'MCP guard: no external interface' >&2; exit 1; }
echo 'MCP guard: kernel tc ingress program attached; external TCP/8001 denied'
