#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real Envoy/CFN/SCOPE/CE transport cases alongside the existing NOA Compose.

The upstream is a controlled HTTP fixture; native NOA agent execution is qualified
separately by demos/docker-compose/noa/verification/responses.py. The activation
lease here is test-only and does not qualify controller containment.
"""
import argparse
import hashlib
import http.client
import json
from pathlib import Path
import subprocess
import tempfile
import time
from urllib.request import Request, urlopen
import uuid
from noa_response_barrier import BarrierLease

ROOT = Path(__file__).resolve().parents[2]
SERVER = r'''
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
import time
class Handler(BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def log_message(self,*args):pass
    def do_POST(self):
        self.rfile.read(int(self.headers['Content-Length']))
        mode=self.path.strip('/')
        bodies={'allow':b'{"result":"a safe train result"}', 'block':b'{"result":"password = synthetic-noa-secret"}',
                'large':b'{"result":"'+b'x'*8192+b'"}', 'malformed':b'{"result":', 'duplicate':b'{"result":{"text":"secret","text":"safe"}}',
                'empty':b'', 'stream':b'data: secret\n\n'}
        body=bodies.get(mode,b'{"result":"late result"}')
        self.send_response(200)
        self.send_header('Content-Type','text/event-stream' if mode=='stream' else 'application/json')
        self.send_header('X-Upstream-Secret','must-not-escape-on-denial')
        if mode=='compressed':self.send_header('Content-Encoding','gzip')
        self.send_header('Transfer-Encoding','chunked')
        if mode=='trailers':self.send_header('Trailer','x-finished')
        self.end_headers()
        try:
            pieces=[body[:len(body)//2],body[len(body)//2:]] if body else []
            for index,part in enumerate(pieces):
                if index:time.sleep(30 if mode=='stalled' else 1.6 if mode=='slow' else .35 if mode in ('allow','block') else 0)
                self.wfile.write(('%x\r\n'%len(part)).encode()+part+b'\r\n');self.wfile.flush()
            self.wfile.write(b'0\r\nx-finished: yes\r\n\r\n' if mode=='trailers' else b'0\r\n\r\n');self.wfile.flush()
        except (BrokenPipeError,ConnectionResetError):pass
ThreadingHTTPServer(('0.0.0.0',8080),Handler).serve_forever()
'''


def docker(*args):
    return subprocess.check_output(['docker', *args], text=True, stderr=subprocess.PIPE).strip()


def publish(trace, span, mas):
    attrs={'event.name':'tool.started','event.id':hashlib.sha256((trace+span).encode()).hexdigest(),
           'event.time':time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime()),'snapshot.version':1,
           'session.id':trace,'application_id':mas,'tool.name':'transport_fixture.request','tool.input':'{"message":"neutral input"}'}
    record={'timeUnixNano':str(time.time_ns()),'traceId':trace,'spanId':span,'body':{'stringValue':'tool.started'},
            'attributes':[{'key':k,'value':{'intValue':str(v)} if isinstance(v,int) else {'stringValue':v}} for k,v in attrs.items()]}
    raw={'resourceLogs':[{'resource':{'attributes':[{'key':'service.name','value':{'stringValue':'noa-trip-planner-mas'}}]},
                         'scopeLogs':[{'scope':{'name':'ioc-response-transport-fixture'},'logRecords':[record]}]}]}
    with urlopen(Request('http://127.0.0.1:4318/v1/logs',json.dumps(raw).encode(),{'Content-Type':'application/json'}),timeout=5) as response:
        assert response.status==200


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--plugin-image',default='ioc-enforcement-sidecar:response-dev')
    parser.add_argument('--envoy-image',required=True)
    parser.add_argument('--upstream-image',default='ioc-noa-mas-envoy:dev')
    parser.add_argument('--network',default='ioc-scale-cf-deployment_default')
    parser.add_argument('--identity',type=Path,default=ROOT/'demos/docker-compose/noa/.local/automatic/identities.json')
    args=parser.parse_args()
    identity=json.loads(args.identity.read_text());agents={w['workload_ref'].split('service:')[1]:w.get('agent_id') for w in identity['workloads']}
    prefix='noa-response-transport-'+uuid.uuid4().hex[:10];containers=[]
    out=ROOT/'integration-results/noa'/prefix;out.mkdir(parents=True)
    evidence={'passed':False,'scope':'controlled upstream + real Envoy, SCOPE, CFN, CE; test-only activation lease','cases':[]}
    try:
        with tempfile.TemporaryDirectory(prefix=prefix) as temp, BarrierLease(temp) as lease:
            directory=Path(temp);directory.chmod(0o755);(directory/'server.py').write_text(SERVER)
            artifact=prefix+'-artifact';containers.append(artifact);docker('create','--name',artifact,args.plugin_image)
            docker('cp',artifact+':/ioc_sidecar_core.so',str(directory/'plugin.so'))
            upstream=prefix+'-upstream';containers.append(upstream)
            docker('run','-d','--name',upstream,'--network',args.network,'--entrypoint','/app/bin/python','-v',str(directory)+':/config:ro',args.upstream_image,'/config/server.py')
            modes={'allow':200,'block':403,'malformed':502,'duplicate':502,'large':413,'stream':415,'compressed':415,'empty':502,'trailers':415,'slow':504,'stalled':504}
            routes=[{'path':'/'+m,'mas_id':identity['mas_id'],'source_agent_id':agents['noa-moderator'],'destination_agent_id':agents['noa-schedule-agent'],
                     'protocol':'a2a','item_kind':'l9_message','operating_model':'hosted','activity_context':'http','allow_insecure_local':True,'upstream_cluster':'fixture'} for m in modes]
            (directory/'profile.json').write_text(json.dumps({'mediation':{'inbound':{'routes':routes},'outbound':{'routes':[]}}}))
            plugin={'name':'envoy.filters.http.golang','typed_config':{'@type':'type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config',
                    'library_id':'ioc-sidecar-core','library_path':'/config/plugin.so','plugin_name':'ioc_sidecar_core',
                    'plugin_config':{'@type':'type.googleapis.com/google.protobuf.StringValue','value':json.dumps(lease.reference('/config/profile.json')|{'direction':'inbound'})}}}
            config={'static_resources':{'listeners':[{'name':'test','address':{'socket_address':{'address':'0.0.0.0','port_value':18080}},'filter_chains':[{'filters':[
                {'name':'envoy.filters.network.http_connection_manager','typed_config':{'@type':'type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager','stat_prefix':'test',
                 'route_config':{'name':'test','virtual_hosts':[{'name':'test','domains':['*'],'routes':[{'match':{'prefix':'/'},'route':{'cluster':'fixture','timeout':'2s'}}]}]},
                 'http_filters':[plugin,{'name':'envoy.filters.http.router','typed_config':{'@type':'type.googleapis.com/envoy.extensions.filters.http.router.v3.Router'}}]}}]}]}],
                'clusters':[{'name':'fixture','type':'STRICT_DNS','connect_timeout':'1s','load_assignment':{'cluster_name':'fixture','endpoints':[{'lb_endpoints':[{'endpoint':{'address':{'socket_address':{'address':upstream,'port_value':8080}}}}]}]}}]}}
            (directory/'envoy.json').write_text(json.dumps(config))
            environment={'CF_ENFORCEMENT_ADDRESS':'ioc-scale-cfn-svc:9003','CF_ENFORCEMENT_ALLOW_PLAINTEXT':'true','CF_ENFORCEMENT_TIMEOUT':'2s',
                         'AUDIT_QUEUE_CAPACITY':'256','AUDIT_RPC_TIMEOUT':'2s','AUDIT_CAPTURE_MAX_BYTES':'4096','AUDIT_REDACT_PATTERNS':'[]','MAX_MEDIATED_BODY_BYTES':'4096',
                         'A2A_RESPONSE_ENABLED':'true','BOUNDARY_ACTIVITY_ENABLED':'true','BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL':'true','BOUNDARY_HOLD_TIMEOUT':'1s',
                         'BOUNDARY_EXPORT_TIMEOUT':'200ms','BOUNDARY_DECISION_RESERVE':'200ms','OTEL_EXPORTER_OTLP_TRACES_ENDPOINT':'http://otel-collector:4318/v1/traces','OTEL_SERVICE_NAME':'noa-trip-planner-mas'}
            envoy=prefix+'-envoy';containers.append(envoy)
            docker('run','-d','--name',envoy,'--network',args.network,'--entrypoint','/usr/local/bin/envoy','-p','127.0.0.1::18080','-v',str(directory)+':/config:ro',*[item for k,v in environment.items() for item in ('-e',k+'='+v)],args.envoy_image,'-c','/config/envoy.json','--concurrency','1','--log-level','warn')
            host,port=docker('port',envoy,'18080/tcp').split(':')
            for _ in range(60):
                try:
                    c=http.client.HTTPConnection(host,int(port),timeout=1)
                    c.request('GET','/readiness-probe');response=c.getresponse();response.read();c.close();break
                except (OSError,http.client.HTTPException):time.sleep(.1)
            else:raise AssertionError('Envoy did not become HTTP ready')
            for mode,expected in modes.items():
                trace=uuid.uuid4().hex;span=uuid.uuid4().hex[:16];publish(trace,span,identity['mas_id'])
                c=http.client.HTTPConnection(host,int(port),timeout=5);started=time.monotonic()
                c.request('POST','/'+mode,body=b'{"message":"neutral input"}',headers={'content-type':'application/json','traceparent':'00-'+trace+'-'+span+'-01'})
                response=c.getresponse();header_ms=round((time.monotonic()-started)*1000);body=response.read().decode();headers=dict(response.getheaders());c.close()
                case={'case':mode,'expected':expected,'status':response.status,'header_ms':header_ms,'body':body,'headers':headers,'trace_id':trace}
                evidence['cases'].append(case)
                assert response.status==expected,case
                # Latency includes request authorization and cannot prove the
                # response decision boundary. noa_response_barrier.py asserts
                # zero raw socket bytes while that decision is explicitly held.
                if mode=='allow':assert body=='{"result":"a safe train result"}',case
                else:assert 'x-upstream-secret' not in {k.lower() for k in headers} and 'synthetic-noa-secret' not in body,case
                print('PASS:',mode,response.status,'headers after',header_ms,'ms',flush=True)
            evidence['passed']=True
    finally:
        for container in reversed(containers):
            if container.endswith('-envoy'):
                logs=subprocess.run(['docker','logs',container],text=True,capture_output=True);(out/'envoy.log').write_text(logs.stdout+logs.stderr)
            subprocess.run(['docker','rm','-f',container],capture_output=True)
        (out/'evidence.json').write_text(json.dumps(evidence,indent=2)+'\n')
        print('Evidence:',out/'evidence.json',flush=True)


if __name__=='__main__':main()
