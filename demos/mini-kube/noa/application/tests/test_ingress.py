# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""HTTP ingress keeps its caller role without executing moderator work."""
import json
import unittest
from unittest.mock import patch
import httpx
from noa_demo.ingress import create_app


class IngressTest(unittest.IsolatedAsyncioTestCase):
    async def invoke(self, handler, path, body=None, headers=None):
        original = httpx.AsyncClient
        upstream = original(transport=httpx.MockTransport(handler), base_url='http://ioc-noa-moderator:8000')
        with patch('noa_demo.ingress.httpx.AsyncClient', return_value=upstream):
            app = create_app()
            async with app.router.lifespan_context(app):
                async with original(transport=httpx.ASGITransport(app=app), base_url='http://caller') as client:
                    if body is None:
                        return await client.get(path)
                    return await client.post(path, content=body, headers=headers)

    async def test_caller_forwards_exact_request_and_preserves_result(self):
        seen = []
        def moderator(request):
            seen.append(request)
            return httpx.Response(200, json={'final_answer':'native moderator answer'})
        body = b'{"question":"Celestia train", "thread_id":"owned-thread"}'
        parent = '00-'+'1'*32+'-'+'2'*16+'-01'
        response = await self.invoke(moderator, '/ask', body, {'content-type':'application/json','traceparent':parent})
        self.assertEqual(response.json(), {'final_answer':'native moderator answer'})
        self.assertEqual(len(seen),1)
        self.assertEqual(str(seen[0].url),'http://ioc-noa-moderator:8000/ask')
        self.assertEqual(seen[0].content,body)
        self.assertEqual(seen[0].headers['traceparent'],parent)

    async def test_readiness_requires_moderator_readiness(self):
        def moderator(request):
            self.assertEqual(str(request.url),'http://ioc-noa-moderator:8000/ready')
            return httpx.Response(503, json={'status':'starting'})
        response = await self.invoke(moderator, '/ready')
        self.assertEqual(response.status_code,503)

    async def test_local_probe_is_ready_before_mediator_admits_moderator_traffic(self):
        def moderator(request):
            self.fail('Local readiness attempted network traffic before admission')

        response = await self.invoke(moderator, '/live')
        self.assertEqual(response.status_code, 200)

    async def test_transport_failure_is_not_replayed(self):
        calls = []
        def moderator(request):
            calls.append(request)
            raise httpx.ReadError('connection lost',request=request)
        response = await self.invoke(moderator,'/ask',b'{"question":"one call"}',{'content-type':'application/json'})
        self.assertEqual(response.status_code,503)
        self.assertEqual(len(calls),1)

    async def test_downstream_failure_is_preserved_without_retry(self):
        calls = []
        def moderator(request):
            calls.append(request)
            return httpx.Response(403,json={'detail':'governed delegation denied'})
        response = await self.invoke(moderator,'/ask',b'{}',{'content-type':'application/json'})
        self.assertEqual(response.status_code,403)
        self.assertEqual(response.json(),{'detail':'governed delegation denied'})
        self.assertEqual(len(calls),1)
