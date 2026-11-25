/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

/* Map-free ELF loader. tc's legacy ELF loader mounts bpffs even for map-free
 * objects, requiring SYS_ADMIN. Load and attach through kernel APIs instead. */
#define _GNU_SOURCE
#include <elf.h>
#include <errno.h>
#include <fcntl.h>
#include <linux/bpf.h>
#include <linux/if_ether.h>
#include <linux/pkt_cls.h>
#include <linux/rtnetlink.h>
#include <arpa/inet.h>
#include <net/if.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <sys/socket.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <unistd.h>

struct request {
    struct nlmsghdr header;
    struct tcmsg tc;
    char attributes[256];
};

static struct rtattr *attribute(struct request *request, unsigned short type, const void *data, size_t size)
{
    struct rtattr *attr = (void *)((char *)request + NLMSG_ALIGN(request->header.nlmsg_len));
    attr->rta_type = type;
    attr->rta_len = RTA_LENGTH(size);
    if (size)
        memcpy(RTA_DATA(attr), data, size);
    request->header.nlmsg_len = NLMSG_ALIGN(request->header.nlmsg_len) + RTA_ALIGN(attr->rta_len);
    return attr;
}

static int attach(int program, const char *device)
{
    unsigned int index = if_nametoindex(device);
    if (!index)
        return -1;
    struct request request = {0};
    request.header.nlmsg_len = NLMSG_LENGTH(sizeof(struct tcmsg));
    request.header.nlmsg_type = RTM_NEWTFILTER;
    request.header.nlmsg_flags = NLM_F_REQUEST | NLM_F_ACK | NLM_F_CREATE | NLM_F_REPLACE;
    request.header.nlmsg_seq = 1;
    request.tc.tcm_family = AF_UNSPEC;
    request.tc.tcm_ifindex = index;
    request.tc.tcm_handle = 1;
    request.tc.tcm_parent = TC_H_MAKE(TC_H_CLSACT, TC_H_MIN_INGRESS);
    request.tc.tcm_info = (1U << 16) | htons(ETH_P_ALL);
    attribute(&request, TCA_KIND, "bpf", sizeof("bpf"));
    struct rtattr *options = attribute(&request, TCA_OPTIONS, NULL, 0);
    attribute(&request, TCA_BPF_FD, &program, sizeof(program));
    attribute(&request, TCA_BPF_NAME, "mcp_ingress_guard", sizeof("mcp_ingress_guard"));
    unsigned int flags = TCA_BPF_FLAG_ACT_DIRECT;
    attribute(&request, TCA_BPF_FLAGS, &flags, sizeof(flags));
    options->rta_len = (char *)&request + request.header.nlmsg_len - (char *)options;
    int netlink = socket(AF_NETLINK, SOCK_RAW, NETLINK_ROUTE);
    struct sockaddr_nl kernel = {.nl_family = AF_NETLINK};
    if (netlink < 0 || sendto(netlink, &request, request.header.nlmsg_len, 0,
                             (void *)&kernel, sizeof(kernel)) < 0)
        return -1;
    char reply[4096];
    ssize_t length = recv(netlink, reply, sizeof(reply), 0);
    if (length < (ssize_t)NLMSG_LENGTH(sizeof(struct nlmsgerr)))
        return -1;
    struct nlmsghdr *header = (void *)reply;
    if (header->nlmsg_type != NLMSG_ERROR)
        return -1;
    struct nlmsgerr *result = NLMSG_DATA(header);
    if (result->error) {
        errno = -result->error;
        return -1;
    }
    close(netlink);
    return 0;
}

int main(int argc, char **argv)
{
    if (argc != 3) {
        fprintf(stderr, "usage: mcp-guard-load object interface\n");
        return 1;
    }
    int object = open(argv[1], O_RDONLY);
    struct stat st;
    if (object < 0 || fstat(object, &st) || st.st_size < sizeof(Elf64_Ehdr)) {
        perror("read BPF object");
        return 1;
    }
    unsigned char *data = mmap(NULL, st.st_size, PROT_READ, MAP_PRIVATE, object, 0);
    if (data == MAP_FAILED) {
        perror("map BPF object");
        return 1;
    }
    Elf64_Ehdr *header = (void *)data;
    if (memcmp(header->e_ident, ELFMAG, SELFMAG) || header->e_ident[EI_CLASS] != ELFCLASS64 ||
        header->e_machine != EM_BPF || header->e_shentsize != sizeof(Elf64_Shdr) ||
        header->e_shoff > st.st_size ||
        header->e_shnum > (st.st_size - header->e_shoff) / sizeof(Elf64_Shdr) ||
        header->e_shstrndx >= header->e_shnum) {
        fprintf(stderr, "unsupported BPF ELF object\n");
        return 1;
    }
    Elf64_Shdr *sections = (void *)(data + header->e_shoff);
    Elf64_Shdr strings = sections[header->e_shstrndx];
    if (strings.sh_offset > st.st_size || strings.sh_size > st.st_size - strings.sh_offset)
        return 1;
    const void *instructions = NULL;
    unsigned int count = 0;
    for (unsigned int i = 0; i < header->e_shnum; i++) {
        Elf64_Shdr section = sections[i];
        if (section.sh_name >= strings.sh_size ||
            !memchr(data + strings.sh_offset + section.sh_name, 0, strings.sh_size - section.sh_name))
            return 1;
        if (strcmp((char *)data + strings.sh_offset + section.sh_name, "classifier"))
            continue;
        if (section.sh_offset > st.st_size || section.sh_size > st.st_size - section.sh_offset ||
            !section.sh_size || section.sh_size % sizeof(struct bpf_insn))
            return 1;
        instructions = data + section.sh_offset;
        count = section.sh_size / sizeof(struct bpf_insn);
    }
    if (!instructions || count > 4096) {
        fprintf(stderr, "missing or oversized classifier\n");
        return 1;
    }
    char log[65536] = {0};
    union bpf_attr attr = {0};
    attr.prog_type = BPF_PROG_TYPE_SCHED_CLS;
    attr.insn_cnt = count;
    attr.insns = (unsigned long)instructions;
    /* Match the Apache-2.0 classifier; it requires no GPL-only helpers. */
    attr.license = (unsigned long)"Apache-2.0";
    attr.log_buf = (unsigned long)log;
    attr.log_size = sizeof(log);
    attr.log_level = 1;
    snprintf(attr.prog_name, sizeof(attr.prog_name), "mcp_guard");
    int program = syscall(__NR_bpf, BPF_PROG_LOAD, &attr, sizeof(attr));
    if (program < 0) {
        fprintf(stderr, "BPF_PROG_LOAD: %s\n%s\n", strerror(errno), log);
        return 1;
    }
    if (attach(program, argv[2])) {
        perror("attach tc BPF program");
        return 1;
    }
    close(program);
    return 0;
}
