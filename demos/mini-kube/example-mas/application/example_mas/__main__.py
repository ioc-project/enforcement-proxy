# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import os
import uvicorn
from .app import create_app

# Native MCP exposes its business listener only on loopback. Envoy's protected
# ingress or the operator-generated native MCP host owns the public transport.
role = os.environ['EXAMPLE_ROLE']
host = os.getenv('MCP_SERVER_HOST', '127.0.0.1') if role == 'mcp' else '0.0.0.0'
port = int(os.getenv('MCP_SERVER_PORT', '8001')) if role == 'mcp' else 8000
uvicorn.run(create_app(), host=host, port=port)
