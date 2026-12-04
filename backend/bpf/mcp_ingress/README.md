<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# MCP ingress guard

The NOA development demos now include a narrowly scoped eBPF MCP ingress guard.
This is an explicit addition to the historical [ADR 0018](../../../docs/decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)
packaging boundary; no host loader, trace propagator or DaemonSet is installed.

`mcp_ingress.c` is a map-free `SCHED_CLS` program attached to every external interface
in the trusted receiver's network namespace. It rejects inbound TCP/8001, all IPv6,
VLAN-tagged frames, IPv4 fragments and IPv4 options. The demo supports ordinary
IPv4 traffic. Other IPv4 ports and ARP continue to work. MCP binds loopback and
shares the trusted Envoy gateway namespace in the guarded Envoy profile. Untrusted
application pods/containers cannot directly reach this HTTP backend.

`loader.c` loads the ELF classifier through `BPF_PROG_LOAD`, then passes its
FD through rtnetlink. This avoids tc's legacy ELF loader attempting to mount bpffs with
`SYS_ADMIN`. The one-shot loader requires only `BPF` and `NET_ADMIN`, root and
unconfined seccomp/AppArmor; it receives no host filesystem mount or host network.
Loading or attachment failure prevents the backend and receiver from starting.
Kernel tc references retain the program after the loader exits. Container restart
retains it; Pod/namespace replacement runs the loader again. Applications drop all
capabilities and cannot detach it. Compose uses an unprivileged namespace anchor.

This protects a specific backend network path. It does not inspect MCP content,
enforce CF dispositions itself, authorize receivers, restrict unrelated application
egress or protect against node/cluster administrators and compromise of the trusted
receiver. No universal non-bypassability or production qualification is asserted.

Run unprivileged policy/configuration tests with Python 3.12 and PyYAML:

```sh
python3 -m unittest discover -s tests -p test_mcp_guard.py -v
docker build -f deployments/docker/Dockerfile.mcp-ingress-guard -t ioc-mcp-ingress-guard:dev .
python3 scripts/integration/mcp_guard_e2e.py
```

The opt-in Docker test creates only uniquely named qualification resources and
cleans them up. It deliberately binds a test backend to `0.0.0.0` and first proves
direct access succeeds. After real kernel attachment it requires direct failure,
loopback/receiver success, rejected unprivileged detach, and persistence across an
application restart. It separately requires loader failure without capabilities.
This is an isolated kernel test; live NOA CF allow/block/outage and backend execution
evidence must be requalified after deployment.

## Qualification evidence

The isolated Docker kernel run on 2026-10-27 is recorded in
`integration-results/mcp-ingress-guard-20261027/evidence.json` (local, ignored).
The wildcard-backend baseline was reachable before attachment. After attachment,
direct TCP/8001 failed, loopback and receiver access passed, unprivileged detach
failed and application restart retained the filter. The loader also failed without
its required capabilities. The artifact records the image ID and tc program ID/tag.
This qualifies the isolated packet boundary, not live Envoy/OpenShell mediation or CF behavior.

The provided `ioc-proxy/backend/bpf` reference was inspected read-only. Its useful
organization is retained here: one feature directory owns its kernel code, loader
and documentation. Its `netolly/flows.c` TC hooks observe flows and return
`TC_ACT_UNSPEC`; they do not deny direct MCP access. `tpinjector`, `generictracer`
and `tls` are candidates for a separately scoped tracing integration. Their Go
attacher discovers processes, manages shared/pinned maps and permits partial module
failure; that lifecycle does not fit this fail-closed init guard. The reference's
`common/tc_act.h` duplicates constants already supplied by `<linux/pkt_cls.h>`;
`common/tc_common.h` carries traceparent scanning and tracing dependencies this
map-free classifier does not need. Those files are not copied as unused code.
