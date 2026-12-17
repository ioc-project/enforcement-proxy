# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real Docker DNS/IP rollover of the UI upstream; opt in without the CF stack."""
import json
import os
from pathlib import Path
import subprocess
import time
import unittest
from urllib.request import Request, urlopen
import uuid

ROOT = Path(__file__).resolve().parents[2]
HTTP_SERVER = '''import json,os
from http.server import BaseHTTPRequestHandler,HTTPServer
class Handler(BaseHTTPRequestHandler):
 def do_GET(self): self.reply(None)
 def do_POST(self): self.reply(json.loads(self.rfile.read(int(self.headers['Content-Length']))))
 def reply(self,body):
  raw=json.dumps({'status':'ready','instance':os.environ['INSTANCE'],'path':self.path,'body':body}).encode()
  self.send_response(200);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(raw)));self.end_headers();self.wfile.write(raw)
HTTPServer(('0.0.0.0',8000),Handler).serve_forever()
'''


@unittest.skipUnless(os.getenv('NOA_DOCKER_UI_DNS_TEST') == '1', 'requires explicit Docker DNS integration opt-in')
class UiDiscoveryTest(unittest.TestCase):
    def docker(self, *args):
        return subprocess.check_output(['docker', *args], text=True, stderr=subprocess.PIPE, timeout=60).strip()

    def test_api_ip_rollover_preserves_ui_process_and_proxy_paths(self):
        network = 'noa-ui-dns-' + uuid.uuid4().hex[:12]
        containers = []
        self.docker('network', 'create', network)
        self.addCleanup(lambda: subprocess.run(['docker', 'network', 'rm', network], capture_output=True))
        def cleanup():
            for container in reversed(containers):
                subprocess.run(['docker', 'rm', '-f', container], capture_output=True)
        self.addCleanup(cleanup)
        def backend(instance, *options):
            cid = self.docker('run', '-d', '--network', network, *options, '-e', 'INSTANCE='+instance,
                              '--entrypoint', 'python3', os.getenv('NOA_DNS_PYTHON_IMAGE', 'ioc-operator-docker:dev'), '-c', HTTP_SERVER)
            containers.append(cid)
            return cid
        first = backend('first', '--network-alias', 'noa')
        ui = self.docker('run', '-d', '--network', network, '-p', '127.0.0.1::80', '--mount',
                         'type=bind,source='+str(ROOT/'qualification/docker-compose/noa/ui/default.conf')+',target=/etc/nginx/conf.d/default.conf,readonly',
                         os.getenv('NOA_DNS_UI_IMAGE', 'ioc-noa-demo-ui:dev'))
        containers.append(ui)
        port = self.docker('port', ui, '80/tcp').split(':')[-1]
        def wait_for(instance):
            deadline = time.monotonic()+20
            last = None
            while time.monotonic()<deadline:
                try:
                    with urlopen('http://127.0.0.1:'+port+'/healthz', timeout=2) as response:
                        last = json.load(response)
                    if last.get('instance') == instance:
                        return
                except OSError as error:
                    last = str(error)
                time.sleep(.5)
            self.fail(f'UI did not follow upstream {instance}: {last}')
        wait_for('first')
        original = json.loads(self.docker('inspect', ui))[0]
        ip = json.loads(self.docker('inspect', first))[0]['NetworkSettings']['Networks'][network]['IPAddress']
        self.docker('rm', '-f', first)
        # Occupy the former address so address reuse cannot conceal stale DNS.
        backend('obsolete-address', '--ip', ip)
        second = backend('second', '--network-alias', 'noa')
        replacement_ip = json.loads(self.docker('inspect', second))[0]['NetworkSettings']['Networks'][network]['IPAddress']
        self.assertNotEqual(ip, replacement_ip)
        wait_for('second')
        body = {'question': 'upstream rollover control'}
        request = Request('http://127.0.0.1:'+port+'/api/ask?mode=control', data=json.dumps(body).encode(), headers={'Content-Type':'application/json'})
        with urlopen(request, timeout=5) as response:
            result = json.load(response)
        self.assertEqual(result, {'status':'ready', 'instance':'second', 'path':'/ask?mode=control', 'body':body})
        current = json.loads(self.docker('inspect', ui))[0]
        self.assertEqual(current['Id'], original['Id'])
        self.assertEqual(current['State']['StartedAt'], original['State']['StartedAt'])
