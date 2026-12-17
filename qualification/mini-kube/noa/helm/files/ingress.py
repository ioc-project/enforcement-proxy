# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native HTTP caller for the Envoy demo's separate moderator workload."""
from contextlib import asynccontextmanager
import os
import ssl

from fastapi import FastAPI, HTTPException, Request, Response
import httpx
import uvicorn


def create_app():
    @asynccontextmanager
    async def lifespan(app):
        url = os.getenv('NOA_MODERATOR_URL', 'http://noa-moderator:8000')
        verify = True
        if url.startswith('https://'):
            verify = ssl.create_default_context(cafile=os.environ['HTTP_CA_FILE'])
            verify.load_cert_chain(os.environ['HTTP_CERT_FILE'], os.environ['HTTP_KEY_FILE'])
        async with httpx.AsyncClient(base_url=url, verify=verify,
                                     timeout=240, trust_env=False) as client:
            app.state.moderator = client
            yield
    app = FastAPI(lifespan=lifespan)

    def result(response):
        return Response(content=response.content, status_code=response.status_code,
                        media_type=response.headers.get('content-type', 'application/json'))

    @app.post('/ask')
    async def ask(request: Request):
        headers = {key: request.headers[key] for key in ('content-type', 'traceparent', 'tracestate') if key in request.headers}
        try:
            return result(await app.state.moderator.post('/ask', content=await request.body(), headers=headers))
        except httpx.HTTPError:
            raise HTTPException(503, 'NOA moderator unavailable') from None

    @app.get('/live')
    async def live():
        # Local readiness precedes the mediated network grant on Kubernetes.
        return {'status': 'ok'}

    @app.get('/ready')
    async def ready():
        try:
            return result(await app.state.moderator.get('/ready', timeout=3))
        except httpx.HTTPError:
            raise HTTPException(503, 'NOA moderator unavailable') from None
    return app


if __name__ == '__main__':
    uvicorn.run(create_app(), host='0.0.0.0', port=8000)
