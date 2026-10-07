import asyncio
import signal
from types import SimpleNamespace

import httpx
import pytest
import uvicorn

import noa_trip_planner.application_runtime as module
from noa_trip_planner.settings import Settings


class Transport:
    def __init__(self, *args, **kwargs):
        self.apps = {'moderator': object()}
        self.connection_id = 'test'
        self.closed = False

    async def start(self, *args, **kwargs):
        pass

    async def close(self):
        self.closed = True

    async def stop(self):
        self.closed = True


@pytest.fixture
def runtime(monkeypatch, tmp_path):
    monkeypatch.setattr(module, 'initialize_observe', lambda *args: None)
    monkeypatch.setattr(module, 'A2ARuntime', Transport)
    monkeypatch.setattr(module, 'SlimA2AMessenger', Transport)
    monkeypatch.setattr(module, 'DefaultRequestHandler', lambda **kwargs: None)
    monkeypatch.setattr(module, 'SRPCHandler', lambda *args: None)
    monkeypatch.setattr(module, 'SpecialistAgentExecutor', lambda *args, **kwargs: SimpleNamespace())
    instance = module.ApplicationRuntime(Settings(
        a2a_enforce_schedule=True, tool_transport='local', oxp_api_url='http://oxp',
        oxp_otlp_url='http://otlp', mas_id='mas', agent_request_timeout_seconds=.08,
        hosted_schedule_socket=str(tmp_path / 'callback.sock')))
    monkeypatch.setattr(instance, '_create_specialists', lambda provider: {
        'schedule_agent': object(), 'itinerary_agent': object(), 'concierge_agent': object()})
    return instance


@pytest.mark.asyncio
async def test_callback_deadline_and_outer_signal_ownership(runtime):
    original = {sig: signal.getsignal(sig) for sig in (signal.SIGINT, signal.SIGTERM)}
    try:
        await runtime.start()
        assert {sig: signal.getsignal(sig) for sig in original} == original
        cancelled = asyncio.Event()
        async def answer(task):
            try:
                await asyncio.sleep(10)
            finally:
                cancelled.set()
        runtime._schedule_executor.answer = answer
        async with httpx.AsyncClient(transport=httpx.ASGITransport(
                app=runtime._callback_server.config.app), base_url='http://callback') as client:
            response = await asyncio.wait_for(client.post('/execute', json={
                'task': 'morning',
                'traceparent': '00-11111111111111111111111111111111-2222222222222222-01'}), .5)
        assert response.status_code == 503
        assert cancelled.is_set()
    finally:
        await asyncio.wait_for(runtime.stop(), .5)
    assert {sig: signal.getsignal(sig) for sig in original} == original


@pytest.mark.asyncio
async def test_startup_timeout_cleans_callback_and_transports(runtime, monkeypatch):
    async def stuck_startup(server, sockets=None):
        await asyncio.sleep(10)
    monkeypatch.setattr(uvicorn.Server, 'startup', stuck_startup)
    try:
        with pytest.raises(RuntimeError, match='ready'):
            await asyncio.wait_for(runtime.start(), .5)
        assert not runtime.ready
        assert runtime._callback_task is None
        assert runtime._hosted_messenger is None
        assert runtime._a2a_runtime is None
    finally:
        if runtime._callback_task:
            runtime._callback_task.cancel()
            await asyncio.gather(runtime._callback_task, return_exceptions=True)
        await asyncio.wait_for(runtime.stop(), .5)


@pytest.mark.asyncio
async def test_shutdown_cancels_stuck_callback_and_closes_client(runtime):
    await runtime.start()
    client = runtime._hosted_messenger.client
    native = runtime._slim_messenger
    transport = runtime._a2a_runtime
    server_task = runtime._callback_task
    server = runtime._callback_server
    class Connection:
        def shutdown(self):
            pass
    try:
        # Keep the actual Uvicorn shutdown waiting on its connection drain.
        server.server_state.connections.add(Connection())
        await asyncio.wait_for(runtime.stop(), .5)
        assert server_task.done()
        assert client.is_closed
        assert native.closed and transport.closed
        assert not runtime.ready
        await runtime.stop()
    finally:
        server.server_state.connections.clear()
        if not server_task.done():
            server_task.cancel()
            await asyncio.gather(server_task, return_exceptions=True)


@pytest.mark.asyncio
async def test_startup_cancellation_cleans_acquired_resources(runtime, monkeypatch):
    entered = asyncio.Event()
    async def stuck_startup(server, sockets=None):
        entered.set()
        await asyncio.sleep(10)
    monkeypatch.setattr(uvicorn.Server, 'startup', stuck_startup)
    task = asyncio.create_task(runtime.start())
    await asyncio.wait_for(entered.wait(), .5)
    client = runtime._hosted_messenger.client
    native = runtime._slim_messenger
    transport = runtime._a2a_runtime
    callback_task = runtime._callback_task
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await asyncio.wait_for(task, .5)
    assert callback_task.done()
    assert client.is_closed
    assert native.closed and transport.closed
    assert not runtime.ready


@pytest.mark.asyncio
async def test_real_uds_callback_contract_and_shutdown(runtime):
    await runtime.start()
    tasks = []
    async def answer(task):
        tasks.append(task)
        return 'train at nine'
    runtime._schedule_executor.answer = answer
    server = runtime._callback_server
    socket = runtime.settings.hosted_schedule_socket
    try:
        async with httpx.AsyncClient(transport=httpx.AsyncHTTPTransport(uds=socket),
                                     base_url='http://callback') as client:
            invalid = await client.post('/execute', json={'task': 'morning'})
            assert invalid.status_code == 400
            assert not tasks
            response = await client.post('/execute', json={
                'task': 'morning',
                'traceparent': '00-11111111111111111111111111111111-2222222222222222-01'})
            assert response.json() == {'result': 'train at nine'}
            assert tasks == ['morning']
    finally:
        await asyncio.wait_for(runtime.stop(), .5)
    from pathlib import Path
    assert not Path(socket).exists()
    assert all(not listener.is_serving() for listener in server.servers)


@pytest.mark.asyncio
async def test_callback_deadline_does_not_wait_for_slow_cancellation(runtime):
    await runtime.start()
    release = asyncio.Event()
    cancelled = asyncio.Event()
    async def answer(task):
        try:
            await asyncio.sleep(10)
        except asyncio.CancelledError:
            cancelled.set()
            await release.wait()
        return 'too late'
    runtime._schedule_executor.answer = answer
    try:
        async with httpx.AsyncClient(transport=httpx.ASGITransport(
                app=runtime._callback_server.config.app), base_url='http://callback') as client:
            response = await asyncio.wait_for(client.post('/execute', json={
                'task': 'morning',
                'traceparent': '00-11111111111111111111111111111111-2222222222222222-01'}), .3)
            assert response.status_code == 503
            assert cancelled.is_set()
    finally:
        release.set()
        await asyncio.wait_for(runtime.stop(), .5)
