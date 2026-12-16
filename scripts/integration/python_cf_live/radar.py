# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise RADAR's benign DebateRunner with local model replies and real Observe."""
import gzip
import json
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Thread
from unittest.mock import patch

from opentelemetry.proto.collector.trace.v1.trace_service_pb2 import ExportTraceServiceRequest
from openai import OpenAI, PermissionDeniedError

from common import observability
from debate import runner
from debate.config import MadConfig
from debate.problems import DebateProblem
from ioc_proxy_cli.gateway_http import model_client, MODEL_BASE_URL
from ioc_proxy_cli.runtime import agent

spans = []


class Sink(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        data = self.rfile.read(int(self.headers['content-length']))
        if self.headers.get('Content-Encoding') == 'gzip':
            data = gzip.decompress(data)
        if self.path.endswith('/traces'):
            for group in ExportTraceServiceRequest.FromString(data).resource_spans:
                for scope in group.scope_spans:
                    for span in scope.spans:
                        spans.append([span.trace_id.hex(), span.span_id.hex(), span.name])
        self.send_response(200)
        self.send_header('Content-Type', 'application/x-protobuf')
        self.end_headers()


blocked = '--blocked' in sys.argv


def enter(name, fn):
    keys = {'Agent 1': 'denied' if blocked else 'one', 'Agent 2': 'two', 'Agent 3': 'three'}
    with agent(keys[name]):
        return observability.run_as_agent(name, fn)


elicit = runner.elicit_decision


def ballot(**kwargs):
    return enter(kwargs['label'], lambda: elicit(**kwargs))


def main():
    sink = ThreadingHTTPServer(('127.0.0.1', 0), Sink)
    Thread(target=sink.serve_forever, daemon=True).start()
    cfg = MadConfig(dataset={'input': 'unused.json'},
                    protocol={'facts': 'shared', 'decisions': 'endpoints', 'rounds': 1, 'seed': 42,
                              'discussion_max_workers': 3},
                    panel={'n': 3, 'models': ('demo',)},
                    llm={'max_attempts': 1, 'structured_output': 'off'},
                    observability={'enabled': True, 'realtime_events': False,
                                   'otlp_endpoint': 'http://127.0.0.1:' + str(sink.server_port)})
    problem = DebateProblem(index=0, task_id='qualification', question='Pick the first option.',
                            options=('Blue', 'Yellow', 'Green'), correct='Blue')
    observability.init_observability(cfg.observability)
    with model_client() as http:
        sdk = OpenAI(api_key='local-fixture', base_url=MODEL_BASE_URL, http_client=http, max_retries=0)
        # Bind the actual runner at its two distinct invocation sites. The
        # endpoint ballots bypass run_as_agent in ce-radar revision 84336ea.
        with (patch('common.llm_client.create_client', return_value=sdk),
              patch.object(runner, 'run_as_agent', enter),
              patch.object(runner, 'elicit_decision', ballot)):
            with observability.debate_session(problem.task_id) as root:
                print('TRACE', format(root.get_span_context().trace_id, '032x'), flush=True)
                try:
                    result = runner.DebateRunner(cfg).run(problem)
                except PermissionDeniedError as exc:
                    if not blocked or exc.status_code != 403:
                        raise
                else:
                    assert result and not blocked
    from opentelemetry import trace
    trace.get_tracer_provider().force_flush()
    trace.get_tracer_provider().shutdown()
    sink.shutdown()
    sink.server_close()
    print('SPANS', json.dumps(spans), flush=True)


if __name__ == '__main__':
    main()
