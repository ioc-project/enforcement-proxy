# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Optional loopback upstream for qualification only. No provider credentials."""
import asyncio
from http.server import BaseHTTPRequestHandler
from http.client import HTTPConnection
import json
import os
from pathlib import Path
import secrets
from unittest.mock import patch

from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client


async def tool(root, params):
    server = StdioServerParameters(command='mcp-server-filesystem', args=[str(root)])
    async with stdio_client(server) as streams, ClientSession(*streams) as session:
        await session.initialize()
        result = await session.call_tool(params['name'], arguments=params['arguments'])
        assert not result.is_error, result
        return result.model_dump(mode='json', by_alias=True, exclude_none=True)


class Live(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        self.server.calls.append((self.path, self.headers['traceparent'].split('-')[2]))
        raw = self.rfile.read(int(self.headers['content-length']))
        data = json.loads(raw)
        if self.path == '/v1/chat/completions':
            assert data['model'] == self.server.model
            client = HTTPConnection('127.0.0.1', self.server.model_port, timeout=60)
            try:
                # Bound CPU time per inference in this local qualification harness.
                data.setdefault('max_tokens', 12)
                client.request('POST', self.path, json.dumps(data), {'Content-Type': 'application/json'})
                response = client.getresponse()
                body = response.read()
                assert response.status == 200 and json.loads(body)['choices'][0]['message']['content']
            finally:
                client.close()
        elif self.path == '/mcp':
            params = data['params']
            assert data['method'] == 'tools/call'
            assert params['name'] in ('read_text_file', 'write_file')
            assert params['arguments']['path'] == str(self.server.target)
            result = asyncio.run(tool(self.server.target.parent, params))
            body = json.dumps(dict(jsonrpc='2.0', id=data['id'], result=result)).encode()
        else:
            return self.send_error(404)
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def filesystem(server, manifest):
    from ioc_proxy_cli.runtime import agent, post_json

    root = Path('filesystem').resolve()
    root.mkdir()
    server.target = root / 'proof.txt'
    original = secrets.token_hex(16)
    server.target.write_text(original)
    trace = secrets.token_hex(16)
    with patch.dict(os.environ, IOC_PYTHON_CLIENTS=manifest):
        for index, (key, name) in enumerate((('three', 'read_text_file'), ('denied', 'write_file'))):
            arguments = {'path': str(server.target)}
            if index:
                arguments['content'] = 'must not be written'
            payload = dict(jsonrpc='2.0', id=index + 1, method='tools/call',
                           params=dict(name=name, arguments=arguments))
            with agent(key):
                status, body = post_json('MCP_SERVER_URL', payload,
                                         traceparent=f'00-{trace}-{secrets.token_hex(8)}-01')
            if index:
                assert status == 403 and server.target.read_text() == original
            else:
                assert status == 200 and original in json.loads(body)['result']['content'][0]['text']
    return 'TRACE ' + trace
