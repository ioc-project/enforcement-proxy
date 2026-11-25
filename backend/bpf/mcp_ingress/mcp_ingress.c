/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

/* IPv4-only NOA demo boundary. Attached to every external ingress interface
 * before the trusted receiver and loopback MCP backend can start. */
#ifdef MCP_GUARD_TEST
#include <stddef.h>
#define TC_ACT_OK 0
#define TC_ACT_SHOT 2
#define INLINE
#else
#include <linux/bpf.h>
#include <linux/pkt_cls.h>
#define INLINE __attribute__((always_inline)) inline
#endif

static INLINE int inspect_packet(const unsigned char *data, const unsigned char *end)
{
    if (data + 14 > end)
        return TC_ACT_SHOT;
    unsigned int ether = ((unsigned int)data[12] << 8) | data[13];
    /* No IPv6 or VLAN support in this deliberately IPv4-only demo. Dropping
     * them entirely also prevents extension-header/tag parser bypasses. */
    if (ether == 0x86dd || ether == 0x8100 || ether == 0x88a8)
        return TC_ACT_SHOT;
    if (ether != 0x0800)
        return TC_ACT_OK;
    /* Reject options too; the demo requires only ordinary IPv4 headers. Fixed
     * offsets also keep loading possible without CAP_PERFMON pointer leaks. */
    if (data + 38 > end || data[14] != 0x45)
        return TC_ACT_SHOT;
    /* Reject all IPv4 fragments, including the initial fragment. */
    if ((data[20] & 0x3f) || data[21])
        return TC_ACT_SHOT;
    if (data[23] != 6)
        return TC_ACT_OK;
    const unsigned char *tcp = data + 34;
    return (((unsigned int)tcp[2] << 8) | tcp[3]) == 8001 ? TC_ACT_SHOT : TC_ACT_OK;
}

#ifdef MCP_GUARD_TEST
int mcp_guard_packet(const unsigned char *data, size_t length)
{
    return inspect_packet(data, data + length);
}
#else
__attribute__((section("classifier"), used))
int mcp_ingress_guard(struct __sk_buff *skb)
{
    return inspect_packet((void *)(long)skb->data, (void *)(long)skb->data_end);
}
/* SCHED_CLS with direct packet access only; no GPL-only BPF helpers. */
char mcp_guard_license[] __attribute__((section("license"), used)) = "Apache-2.0";
#endif
