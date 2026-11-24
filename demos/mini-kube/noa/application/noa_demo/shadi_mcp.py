# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Start the original NOA MCP server with native SHADi OTLP transport."""
import os

from noa_demo.observe_socket import socket_exporters


def main():
    with socket_exporters(os.getenv("OTLP_HTTP_ENDPOINT")):
        from noa_trip_planner.tooling.mcp_server import main as original_main
        return original_main()


if __name__ == "__main__":
    raise SystemExit(main())
