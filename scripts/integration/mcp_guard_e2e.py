#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Opt-in Docker kernel test; never touches demo containers or Kubernetes."""
import argparse
import json
import subprocess
import time
import uuid


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--guard-image", default="ioc-mcp-ingress-guard:dev")
    parser.add_argument("--python-image", default="ioc-enforcement-shadi-host:dev")
    args = parser.parse_args()
    prefix = "ioc-mcp-guard-qualification-" + uuid.uuid4().hex[:10]
    containers = []

    def docker(*command, check=True):
        result = subprocess.run(["docker", *command], text=True, capture_output=True)
        if check and result.returncode:
            raise RuntimeError(result.stderr + result.stdout)
        return result

    def start(name, image, *command, options=()):
        containers.append(name)
        docker("run", "-d", "--name", name, "--cap-drop=ALL", *options, image, *command)

    def probe(address, port, network):
        script = "import socket; s=socket.create_connection((" + repr(address) + "," + str(port) + "),timeout=1); s.close()"
        return docker("run", "--rm", "--network", network, "--cap-drop=ALL", "--entrypoint", "python",
                      args.python_image, "-c", script, check=False).returncode == 0

    docker("network", "create", prefix)
    try:
        anchor = prefix + "-net"
        start(anchor, args.guard_image, "-c", "sleep infinity", options=("--network", prefix, "--entrypoint", "/bin/sh"))
        address = json.loads(docker("inspect", anchor).stdout)[0]["NetworkSettings"]["Networks"][prefix]["IPAddress"]
        server = prefix + "-server"
        # Deliberately bind wildcard: packet filtering must stand independently
        # of the loopback setting in the real demo.
        program = "import http.server,threading; threading.Thread(target=http.server.HTTPServer(('0.0.0.0',8001),http.server.BaseHTTPRequestHandler).serve_forever,daemon=True).start(); http.server.HTTPServer(('0.0.0.0',8444),http.server.BaseHTTPRequestHandler).serve_forever()"
        start(server, args.python_image, "-c", program, options=("--network", "container:" + anchor, "--entrypoint", "python"))
        for _ in range(20):
            if probe(address, 8001, prefix):
                break
            time.sleep(.1)
        else:
            raise AssertionError("baseline external MCP port is not reachable")
        missing = docker("run", "--rm", "--network", "container:" + anchor, "--cap-drop=ALL", args.guard_image, check=False)
        assert missing.returncode != 0, "loader unexpectedly succeeded without required capabilities"
        loaded = docker("run", "--rm", "--network", "container:" + anchor, "--cap-drop=ALL", "--cap-add=NET_ADMIN", "--cap-add=BPF",
                        "--security-opt", "seccomp=unconfined", "--security-opt", "apparmor=unconfined", args.guard_image)
        assert "kernel tc ingress program attached" in loaded.stdout
        attachment = docker("run", "--rm", "--network", "container:" + anchor, "--cap-drop=ALL", "--entrypoint", "tc",
                            args.guard_image, "filter", "show", "dev", "eth0", "ingress").stdout.strip()
        assert "direct-action" in attachment and "mcp_ingress_guard" in attachment, attachment
        assert not probe(address, 8001, prefix), "direct TCP/8001 bypassed kernel guard"
        assert probe("127.0.0.1", 8001, "container:" + anchor), "trusted loopback MCP path broken"
        assert probe(address, 8444, prefix), "trusted receiver port broken"
        detach = docker("run", "--rm", "--network", "container:" + anchor, "--cap-drop=ALL", "--entrypoint", "tc",
                        args.guard_image, "qdisc", "del", "dev", "eth0", "clsact", check=False)
        assert detach.returncode != 0, "unprivileged workload detached the guard"
        docker("restart", server)
        assert not probe(address, 8001, prefix), "application restart detached kernel guard"
        assert probe("127.0.0.1", 8001, "container:" + anchor), "restarted loopback path broken"
        print(json.dumps({"baseline_direct_reachable": True, "missing_capabilities_fail_closed": True,
                          "direct_mcp_blocked": True, "loopback_allowed": True,
                          "receiver_port_allowed": True, "unprivileged_detach_rejected": True,
                          "kernel_attachment": attachment,
                          "guard_survives_application_restart": True}))
    finally:
        for name in reversed(containers):
            docker("rm", "-f", name, check=False)
        docker("network", "rm", prefix, check=False)


if __name__ == "__main__":
    main()
