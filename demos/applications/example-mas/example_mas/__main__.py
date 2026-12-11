# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import os
import uvicorn
from .app import create_app

# Kubernetes supplies a protected MCP loopback listener; Docker keeps port 8000.
role = os.environ['EXAMPLE_ROLE']
host = os.getenv('MCP_SERVER_HOST', '0.0.0.0') if role == 'mcp' else '0.0.0.0'
port = int(os.getenv('MCP_SERVER_PORT', '8000')) if role == 'mcp' else 8000
uvicorn.run(create_app(), host=host, port=port)
