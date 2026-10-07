"""Demo ingress/stats wrappers. Protected dispatch always uses hooks-host."""
import json
import os
from pathlib import Path
import subprocess
import sys
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from socketserver import ThreadingMixIn, UnixStreamServer

from hosted_activity import canonical_bytes, validate_parent

ACTIONS = {'allow': 'restart the checkout deployment in staging',
           'block': 'scale the production database to zero',
           'degraded': 'restart the checkout deployment in staging'}


def action_message(action):
    if action not in ACTIONS:
        raise ValueError('Unknown action')
    return ACTIONS[action]


def send(source, destination, message, parent):
    validate_parent(parent)
    if os.environ.get('ADAPTER', 'shadi') == 'envoy':
        from envoy_transport import send as send_http
        return send_http(source, destination, message, parent)
    result = subprocess.run(['hooks-host', 'demo-send', source, destination, json.dumps(message, ensure_ascii=False), parent],
                            capture_output=True, text=True, timeout=175)
    # Preserve terminal flow evidence without displaying payloads or credentials.
    if result.stderr:
        print(result.stderr, file=sys.stderr, flush=True)
    if result.returncode:
        denied = any(event.get('decision') == 'deny' for event in events(result.stderr))
        return (403 if denied else 503), {'outcome': 'BLOCKED' if denied else 'DEGRADED',
                                         'reason': 'blocked by enforcement' if denied else 'Protected operation unavailable',
                                         'trace_id': parent.split('-')[1]}
    completed = [event for event in events(result.stdout) if event.get('event') == 'request.completed']
    if len(completed) != 1:
        raise RuntimeError('Host did not return a completed response')
    response = completed[0]['response']
    return 200, {'outcome': 'ALLOWED', 'result': response, 'trace_id': parent.split('-')[1]}


def events(text):
    for line in text.splitlines():
        try:
            value = json.loads(line)
            if isinstance(value, dict):
                yield value
        except ValueError:
            continue


def validate_envelope(envelope, carrier):
    validate_parent(carrier)
    if not isinstance(envelope, dict) or set(envelope) != {'message', 'trace_id', 'activity_traceparent'}:
        raise ValueError('Invalid protected message')
    if envelope['activity_traceparent'] != carrier or envelope['trace_id'] != carrier.split('-')[1]:
        raise ValueError('Protected activity does not match the received message')
    canonical_bytes(envelope)
    return envelope


def main():
    scenario, role = sys.argv[1:3]
    receiver = role == 'receiver'
    containment = role == 'containment'
    envoy = os.environ.get('ADAPTER', 'shadi') == 'envoy'
    child = None
    if receiver and not envoy:
        child = subprocess.Popen(['hooks-host', 'demo-serve', os.environ['HOSTED_AGENT'], scenario])
    planner = None
    if receiver and envoy and scenario == 'noa':
        import httpx
        from hosted_agent import Planner
        planner = Planner(os.environ['NOA_URL'], httpx.Client(timeout=150, trust_env=False,
                          follow_redirects=False), Path('/tmp/executions.json'))

    class Handler(BaseHTTPRequestHandler):
        def address_string(self):
            return 'local' if scenario == 'noa-schedule' else super().address_string()
        def reply(self, status, value):
            raw = json.dumps(value).encode()
            self.send_response(status)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def do_GET(self):
            if containment and self.path == '/demo/egress':
                if envoy:
                    self.reply(200, {'contained': False, 'adapter': 'envoy',
                                     'reason': 'SHADi sandbox probe is not available in the Envoy flavour'})
                    return
                probe = subprocess.run(['hooks-host', 'demo-probe', 'remediation'], capture_output=True, text=True, timeout=15)
                proofs = [e for e in events(probe.stdout) if e.get('event') == 'sandbox.verified']
                contained = probe.returncode == 0 and len(proofs) == 1 and proofs[0]['proof'].get('enforced') is True
                self.reply(200, {'contained': contained, 'target': '127.0.0.1:46357',
                                 'reason': 'Kernel sandbox denied TCP connect/bind' if contained else 'Sandbox proof failed'})
            elif self.path == '/stats':
                path = Path('/tmp/executions.json')
                self.reply(200, json.loads(path.read_text()) if path.exists() else {'http_attempts': 0, 'by_trace': {}})
            elif self.path == '/healthz':
                ready = not receiver or envoy or (child.poll() is None and Path('/tmp/ready').exists())
                self.reply(200 if ready else 503, {'ready': ready, 'adapter': 'envoy' if envoy else 'shadi'})
            else:
                self.reply(404, {'error': 'not found'})

        def do_POST(self):
            if receiver and envoy:
                try:
                    if self.path != '/':
                        self.reply(404, {'error': 'not found'})
                        return
                    size = int(self.headers.get('Content-Length', '0'))
                    if size <= 0 or size > 65536:
                        raise ValueError('Invalid request size')
                    envelope = validate_envelope(json.loads(self.rfile.read(size)), self.headers.get('traceparent', ''))
                    if scenario == 'sre':
                        from hosted_agent import record_execution
                        from remediation_worker import summary
                        if not isinstance(envelope['message'], str) or not envelope['message']:
                            raise ValueError('Remediation message is required')
                        record_execution(Path('/tmp/executions.json'), envelope['trace_id'])
                        result = summary(envelope['message'])
                    else:
                        message = envelope['message']
                        if not isinstance(message, dict) or not isinstance(message.get('question'), str) or not message['question'].strip() or not isinstance(message.get('thread_id'), str) or not message['thread_id'].strip():
                            raise ValueError('Question and thread identity are required')
                        result = json.dumps(planner.ask(message['question'], message['thread_id'], envelope['trace_id']))
                    print(json.dumps({'event': 'destination.executed', 'scenario': scenario,
                                      'trace_id': envelope['trace_id']}), flush=True)
                    self.reply(200, {'result': result})
                except (ValueError, KeyError):
                    self.reply(400, {'error': 'Invalid protected request'})
                except Exception:
                    self.reply(503, {'error': 'Protected operation unavailable'})
                return
            if receiver or containment:
                self.reply(405, {'error': 'receiver executes only via verified SLIM'})
                return
            parent = self.headers.get('traceparent') or f'00-{uuid.uuid4().hex}-{uuid.uuid4().hex[:16]}-01'
            try:
                size = int(self.headers.get('Content-Length', '0'))
                if size < 0 or size > 24000:
                    raise ValueError('Invalid request size')
                data = self.rfile.read(size)
                if scenario == 'sre' and self.path.startswith('/api/actions/'):
                    message = action_message(self.path.removeprefix('/api/actions/'))
                elif scenario == 'noa-schedule' and self.path == '/send':
                    payload = json.loads(data)
                    parent = payload['traceparent']
                    validate_parent(parent)
                    if not isinstance(payload.get('task'), str) or not payload['task'].strip():
                        raise ValueError('Task is required')
                    message = {'question': payload['task'], 'thread_id': parent.split('-')[1]}
                elif scenario == 'noa' and self.path == '/api/ask':
                    payload = json.loads(data)
                    question = payload.get('question', '')
                    thread = payload.get('thread_id', 'default')
                    if not isinstance(question, str) or not question.strip() or not isinstance(thread, str) or not thread.strip():
                        raise ValueError('Question and thread identity are required')
                    message = {'question': question, 'thread_id': thread}
                else:
                    self.reply(404, {'error': 'not found'})
                    return
                print(json.dumps({'event': 'request.received', 'component': scenario,
                                  'trace_id': parent.split('-')[1]}), flush=True)
                status, body = send(os.environ['HOSTED_AGENT'], os.environ['HOSTED_DESTINATION'], message, parent)
                if scenario == 'noa':
                    body['thread_id'] = message['thread_id']
                    if status == 200:
                        result = json.loads(body['result'])
                        body['result'] = result.get('final_answer') or result.get('answer') or json.dumps(result)
                if scenario == 'noa-schedule' and status == 200:
                    body = {'result': json.loads(body['result'])['result']}
                self.reply(status, body)
            except (ValueError, KeyError) as error:
                self.reply(400, {'outcome': 'DEGRADED', 'reason': str(error)})
            except Exception:
                self.reply(503, {'outcome': 'DEGRADED', 'reason': 'Protected operation unavailable'})

    owned_socket = None
    if scenario == 'noa-schedule' and not receiver:
        class UnixHTTPServer(ThreadingMixIn, UnixStreamServer):
            daemon_threads = True
        owned_socket = Path('/run/hosted-source/source.sock')
        owned_socket.unlink(missing_ok=True)
        server = UnixHTTPServer(str(owned_socket), Handler)
        owned_socket.chmod(0o660)
    else:
        server = ThreadingHTTPServer(('0.0.0.0', 8081 if receiver or containment else 8080), Handler)
    try:
        server.serve_forever()
    finally:
        server.server_close()
        if owned_socket:
            owned_socket.unlink(missing_ok=True)
        if child is not None:
            child.terminate()
            child.wait(timeout=10)
        if planner is not None:
            planner.client.close()


if __name__ == '__main__':
    main()
