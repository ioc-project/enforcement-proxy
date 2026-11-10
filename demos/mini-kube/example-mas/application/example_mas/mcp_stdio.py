# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Byte transport only: the native MCP trusted host owns identity and authorization."""
import os
import select
import socket
import sys


def main():
    with socket.socket(socket.AF_UNIX) as connection:
        connection.connect(os.getenv("EXAMPLE_MCP_SOCKET", "/run/mcp/mcp.sock"))
        while True:
            ready, _, _ = select.select([sys.stdin.buffer, connection], [], [])
            if sys.stdin.buffer in ready:
                data = os.read(sys.stdin.fileno(), 65536)
                if not data:
                    return
                connection.sendall(data)
            if connection in ready:
                data = connection.recv(65536)
                if not data:
                    return
                sys.stdout.buffer.write(data)
                sys.stdout.buffer.flush()


if __name__ == "__main__":
    main()
