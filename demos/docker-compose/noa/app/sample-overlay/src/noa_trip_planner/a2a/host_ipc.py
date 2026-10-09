"""Private framing for the trusted demo host. No direct-send fallback."""
import asyncio
import json
import os
from pathlib import Path
import socket
import stat
import struct

from opentelemetry.context import attach, detach
from opentelemetry.propagate import extract


class AuthorizationDenied(RuntimeError):
    pass


async def read_frame(reader, maximum):
    length = struct.unpack("!I", await reader.readexactly(4))[0]
    if not 0 < length <= maximum:
        raise ValueError("invalid private host frame")
    return json.loads(await reader.readexactly(length))


async def write_frame(writer, value, maximum):
    data = json.dumps(value, separators=(",", ":")).encode()
    if len(data) > maximum:
        raise ValueError("private host frame too large")
    writer.write(struct.pack("!I", len(data)) + data)
    await writer.drain()


async def send(socket_path, destination, body, activity):
    async with asyncio.timeout(180):
        reader, writer = await asyncio.open_unix_connection(socket_path)
        try:
            await write_frame(writer, {"destination": destination, "body": body, "activity": activity}, 128*1024)
            result = await read_frame(reader, 1024*1024)
            if result.get("error") == "blocked":
                raise AuthorizationDenied("Sender authorization denied")
            if result.get("error") or str(result.get("response", "")).startswith("agent error:"):
                raise RuntimeError("SHADi sender authorization or execution failed")
            if not isinstance(result.get("response"), str):
                raise RuntimeError("missing host response")
            return result["response"]
        finally:
            writer.close()
            await writer.wait_closed()


async def serve(path, answer):
    path = Path(path)
    if path.exists():
        if not stat.S_ISSOCK(path.lstat().st_mode):
            raise RuntimeError("callback path is not a socket")
        with socket.socket(socket.AF_UNIX) as probe:
            try:
                probe.connect(str(path))
            except ConnectionRefusedError:
                path.unlink()
            else:
                raise RuntimeError("callback socket already owned")
    slots = asyncio.Semaphore(16)

    async def handle(reader, writer):
        try:
            async with asyncio.timeout(160), slots:
                frame = await read_frame(reader, 128*1024)
                body = json.loads(frame["body"])
                question = "\n".join(p["text"] for p in body["parts"] if isinstance(p.get("text"), str))
                if not question:
                    raise ValueError("A2A text required")
                token = attach(extract({"traceparent":frame["traceparent"]}))
                try:
                    response = await answer(question)
                finally:
                    detach(token)
                await write_frame(writer, {"response":response}, 65536)
        except Exception:
            try:
                await write_frame(writer, {"error":"execution_failed"}, 65536)
            except (ConnectionError, OSError):
                pass
        finally:
            writer.close()
            await writer.wait_closed()

    server = await asyncio.start_unix_server(handle, path=path)
    path.chmod(0o660)
    if group := os.getenv("SHADI_SOCKET_GID"):
        os.chown(path, -1, int(group))
    return server
