# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native NOA entrypoints with independent execution receipts, not a transport adapter."""
from importlib.metadata import entry_points
import json
import os
from pathlib import Path
import threading
import uuid


RECEIPT = Path('/tmp/noa-execution.json')


def instrument_tools(server, path=RECEIPT):
    """Count tools/call at the native server, including failed attempts."""
    instance = uuid.uuid4().hex
    lock = threading.Lock()
    count = 0

    def publish():
        pending = path.with_suffix('.pending')
        pending.write_text(json.dumps({'instance_id': instance, 'count': count}))
        pending.replace(path)

    publish()
    async def receive(context, call_next):
        nonlocal count
        if context.method == 'tools/call':
            with lock:
                count += 1
                publish()
        return await call_next(context)

    server.middleware.append(receive)


def main():
    if os.environ.get('AGENT_ROLE') == 'mcp':
        # Use the installed upstream console entrypoint, not a copied server.
        matches = list(entry_points(group='console_scripts', name='mcp-server'))
        if len(matches) != 1:
            raise RuntimeError('Expected exactly one native NOA mcp-server entrypoint')
        start = matches[0].load()
        from noa_trip_planner.tooling.mcp_server import mcp
        instrument_tools(mcp)
        start()
    else:
        from noa_demo.execution import main as native_main
        native_main()


if __name__ == '__main__':
    main()
