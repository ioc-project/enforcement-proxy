"""Demo-owned publication, using the same OXP helper as the SHADi hosts."""
import asyncio
import json

from google.protobuf.json_format import MessageToDict


async def publish_http(source, destination, message, text, parent):
    held = {"source": source, "destination": destination, "parent": parent,
            "text": text, "body": MessageToDict(message)}
    process = await asyncio.create_subprocess_exec(
        "demo-propose", stdin=asyncio.subprocess.PIPE,
        stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
    try:
        output, _ = await asyncio.wait_for(
            process.communicate(json.dumps(held).encode()), timeout=5)
    except BaseException:
        if process.returncode is None:
            process.kill()
        await process.wait()
        raise
    if process.returncode:
        raise RuntimeError("Proposed activity publication failed; request not sent")
    reference = json.loads(output)
    return f"00-{reference['trace_id']}-{reference['span_id']}-01"
