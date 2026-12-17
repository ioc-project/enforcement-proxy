# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Independent execution receipts around the published NOA application's calls.

Mounted by the demos, without rebuilding or changing the upstream application.
Counts entry to real application functions, including calls which later fail;
health checks, authorization, HTTP ingress and telemetry exports do not count.
"""
from functools import wraps
import threading
import uuid


def instrument(app, specialist_class, *, coordinator=None):
    instance_id = uuid.uuid4().hex
    count = 0
    lock = threading.Lock()

    def counted(call):
        @wraps(call)
        async def execute(*args, **kwargs):
            nonlocal count
            with lock:
                count += 1
            return await call(*args, **kwargs)
        return execute

    specialist_class.answer = counted(specialist_class.answer)
    if coordinator is not None:
        coordinator.ask_question = counted(coordinator.ask_question)

    @app.get('/execution-count')
    def snapshot():
        with lock:
            return {'instance_id': instance_id, 'count': count}


def main():
    # Import the published application's actual objects before its lifecycle
    # creates specialists, then run its original HTTP entrypoint unchanged.
    from noa_trip_planner import api
    from noa_trip_planner.agents.base_agent import SpecializedAgent
    instrument(api.app, SpecializedAgent, coordinator=api)
    api.main()


if __name__ == '__main__':
    main()
