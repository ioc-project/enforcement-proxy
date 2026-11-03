"""Native NOA entrypoints with independent execution receipts, not a transport adapter."""
from functools import wraps
from importlib.metadata import entry_points
import json
import os
from pathlib import Path
import threading
import uuid


RECEIPT = Path('/tmp/noa-execution.json')


def instrument_tools(function_tool, path=RECEIPT):
    """Count entry to real FastMCP function tools, including failed attempts."""
    instance = uuid.uuid4().hex
    lock = threading.Lock()
    count = 0

    def publish():
        pending = path.with_suffix('.pending')
        pending.write_text(json.dumps({'instance_id': instance, 'count': count}))
        pending.replace(path)

    publish()
    original = function_tool.run

    @wraps(original)
    async def run(*args, **kwargs):
        nonlocal count
        with lock:
            count += 1
            publish()
        return await original(*args, **kwargs)

    function_tool.run = run


def main():
    if os.environ.get('AGENT_ROLE') == 'mcp':
        from fastmcp.tools.tool import FunctionTool
        instrument_tools(FunctionTool)
        # Use the installed upstream console entrypoint, not a copied server.
        matches = list(entry_points(group='console_scripts', name='mcp-server'))
        if len(matches) != 1:
            raise RuntimeError('Expected exactly one native NOA mcp-server entrypoint')
        matches[0].load()()
    else:
        from noa_demo.execution import main as native_main
        native_main()


if __name__ == '__main__':
    main()
