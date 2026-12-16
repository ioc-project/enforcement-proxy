# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Run two agents against a declared chat model. Use a test account."""
import json
import os

from opentelemetry import trace
from opentelemetry.sdk.trace import TracerProvider

from ioc_proxy_cli.runtime import as_agent, current_agent, post_json


def ask(prompt):
    with trace.get_tracer(__name__).start_as_current_span(current_agent() + '.chat'):
        status, body = post_json('OPENAI_BASE_URL', {
            'model': os.environ['MODEL_NAME'],
            'messages': [{'role': 'user', 'content': prompt}],
        }, headers={'Authorization': 'Bearer ' + os.environ['OPENAI_API_KEY']})
        if status != 200:
            raise RuntimeError(f'{current_agent()} received HTTP {status}')
        return json.loads(body)['choices'][0]['message']['content']


@as_agent('researcher')
def research(question):
    return ask(question)


@as_agent('supervisor')
def summarize(answer):
    return ask('Summarize in one sentence: ' + answer)


def run(workflow):
    # Standalone example only. Keep the existing provider in an instrumented app.
    trace.set_tracer_provider(TracerProvider())
    with trace.get_tracer(__name__).start_as_current_span('example.run') as root:
        print(f'Trace {root.get_span_context().trace_id:032x}', flush=True)
        print(workflow('What causes a solar eclipse?'))


if __name__ == '__main__':
    run(lambda question: summarize(research(question)))
