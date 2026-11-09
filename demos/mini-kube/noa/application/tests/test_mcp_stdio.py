# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The demo shim forwards bytes only; it has no authorization or identity logic."""
import os
import socket
import threading
import unittest


class McpStdioTest(unittest.TestCase):
    def test_bidirectional_bytes_and_eof_without_protocol_rewriting(self):
        # A fake socket is injected only in this isolated transport test.
        from unittest.mock import patch
        from noa_demo import mcp_stdio
        server, client = socket.socketpair()
        request = b'{"jsonrpc":"2.0","id":1,"method":"tools/list"}\n'
        reply = b'{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}\n'
        read_fd, write_fd = os.pipe()
        out_read, out_write = os.pipe()
        with os.fdopen(read_fd, 'rb', buffering=0) as incoming, os.fdopen(out_write,'wb',buffering=0) as outgoing:
            class Connection:
                def __enter__(self): return self
                def __exit__(self,*args): client.close()
                def connect(self,path): pass
                def fileno(self): return client.fileno()
                def sendall(self,data): client.sendall(data)
                def recv(self,length): return client.recv(length)
            from types import SimpleNamespace
            with patch.object(mcp_stdio.socket,'socket',return_value=Connection()), \
                    patch.object(mcp_stdio.sys,'stdin',SimpleNamespace(buffer=incoming,fileno=incoming.fileno)), \
                    patch.object(mcp_stdio.sys,'stdout',SimpleNamespace(buffer=outgoing)):
                thread=threading.Thread(target=mcp_stdio.main)
                thread.start()
                os.write(write_fd,request)
                self.assertEqual(server.recv(65536),request)
                server.sendall(reply)
                self.assertEqual(os.read(out_read,65536),reply)
                os.close(write_fd)
                thread.join(timeout=2)
                self.assertFalse(thread.is_alive())
        server.close()
        os.close(out_read)
