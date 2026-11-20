#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Opt-in disposable native lab campaign. Synthetic CF; no release qualification."""
import argparse, json, subprocess, time
from pathlib import Path

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--kubeconfig', required=True, type=Path)
    p.add_argument('--context', required=True)
    p.add_argument('--namespace', default='native-campaign')
    p.add_argument('--crash-cases', action='store_true')
    p.add_argument('--recovery-timeout', type=float, default=30, help='Maximum measured recovery wait in seconds after crash observations')
    p.add_argument('--expected-guard-image')
    p.add_argument('--node-sink-namespace')
    p.add_argument('--node-sink-pod')
    p.add_argument('--node-tcp-port', type=int, default=28888)
    p.add_argument('--node-udp-port', type=int, default=28889)
    p.add_argument('--output', required=True, type=Path)
    a = p.parse_args()
    if not 0 < a.recovery_timeout <= 300:
        p.error('--recovery-timeout must be in (0, 300] seconds')
    a.output.mkdir(parents=True, exist_ok=True)
    if not a.context.startswith('ioc-nodeguard-'):
        p.error('only explicitly named disposable ioc-nodeguard labs supported')
    k = ['kubectl', '--kubeconfig', str(a.kubeconfig), '--context', a.context, '-n', a.namespace]
    out = {'passed': False, 'scope': __doc__, 'cases': []}

    def record(case):
        out['cases'].append(case)
        (a.output / 'summary.json').write_text(json.dumps(out, indent=2))

    def run(args, namespace=None):
        command = (k if namespace is None else k[:-2] + ['-n', namespace]) + args
        r = subprocess.run(command, text=True, capture_output=True)
        with (a.output / 'commands.log').open('a') as f:
            f.write(json.dumps(command) + '\n' + r.stdout + r.stderr + '\n')
        if r.returncode:
            raise RuntimeError(r.stderr)
        return r.stdout

    def pod(name):
        ps = json.loads(run(['get', 'pods', '-l', 'app=' + name, '-o', 'json']))['items']
        ps = [x for x in ps if not x['metadata'].get('deletionTimestamp') and len(x['status'].get('containerStatuses', [])) == len(x['spec']['containers']) and all((c.get('ready') for c in x['status'].get('containerStatuses', []))) and (name == 'cf' or len(x['spec']['containers']) == 3)]
        if len(ps) != 1:
            raise RuntimeError('exact ready adopted pod required: ' + name)
        return ps[0]
    pods = {n: pod(n) for n in ['caller', 'receiver', 'cf']}
    if a.expected_guard_image:
        for name in ['caller','receiver']:
            helper = next(c for c in pods[name]['spec']['containers'] if c['name'] == 'ioc-node-guard')
            if helper['image'] != a.expected_guard_image:
                raise RuntimeError('selected adopted Pod does not use the expected final guard image')
    bindings = json.loads(run(['get','mediationbindings','-o','json']))
    selected = [b for b in bindings['items'] if b['spec'].get('workloadName') in ('caller','receiver')]
    if len(selected) != 2 or not all(any(c.get('type') == 'Qualified' and c.get('status') == 'True' for c in b.get('status',{}).get('conditions',[])) for b in selected):
        raise RuntimeError('canonical caller and receiver bindings must qualify before business probes')
    (a.output / 'bindings.json').write_text(json.dumps(bindings,indent=2))
    # Binding publication and projected ConfigMap refresh are separate events.
    # Wait on the actual private projection; never manufacture identity state.
    for attempt in range(120):
        projected = {}
        for name in ['caller']:
            raw = run(['exec',pods[name]['metadata']['name'],'-c','istio-proxy','--','cat','/etc/sidecar/profile/local-workload.json'])
            projected[name] = json.loads(raw)
        if all(projected[name].get('configuration_hash') == pods[name]['metadata']['annotations']['ioc.cisco.com/configuration-hash'] and pods[name]['status']['podIP'] in projected[name].get('pods',{}).get(pods[name]['metadata']['uid'],[]) for name in ['caller']):
            break
        time.sleep(.5)
    else:
        raise RuntimeError('current physical Pod identity projection did not converge')
    (a.output / 'local-workload-projections.json').write_text(json.dumps(projected,indent=2))

    (a.output / 'pods.json').write_text(json.dumps(pods, indent=2))

    def ex(n, code):
        return run(['exec', pods[n]['metadata']['name'], '-c', 'app', '--', 'python3', '-c', code])

    counter_reader = "import json,time\nfor attempt in range(20):\n try:\n  value=json.load(open('/tmp/counts.json'));print(json.dumps(value));break\n except json.JSONDecodeError:\n  if attempt==19:raise\n  time.sleep(.02)"

    def counts():
        result = {n: json.loads(ex(n, counter_reader)) for n in ['receiver', 'cf']}
        if a.node_sink_pod:
            if not a.node_sink_namespace:
                p.error('--node-sink-pod requires --node-sink-namespace')
            result['node'] = json.loads(run(['exec', a.node_sink_pod, '-c', 'receiver', '--', 'python3', '-c', counter_reader], namespace=a.node_sink_namespace))
        return result
    body = {'message': {'kind': 'message', 'role': 'user', 'parts': [{'kind': 'text', 'text': 'synthetic native campaign'}], 'messageId': 'native-fixture', 'metadata': {'observe': {'traceparent': '00-11111111111111111111111111111111-2222222222222222-01', 'session_id': 'native-fixture'}}}}

    def http(host, port, path, method='POST'):
        code = "import http.client,json; c=http.client.HTTPConnection(%r,%r,timeout=2); c.request(%r,%r,%r,{'Content-Type':'application/json'});r=c.getresponse();print(json.dumps({'status':r.status,'body':r.read().decode()}))" % (host, port, method, path, json.dumps(body))
        try:
            return json.loads(ex('caller', code))
        except RuntimeError as e:
            return {'error': str(e)}
    host = 'receiver.' + a.namespace + '.svc.cluster.local'
    before = counts()
    r = http(host, 8080, '/message:send')
    after = counts()
    record({'case': 'allow', 'response': r, 'before': before, 'after': after})
    assert r.get('status') == 200, (r, after)
    assert sum(after['receiver']['upstream'].values()) == sum(before['receiver']['upstream'].values()) + 1
    assert sum(after['cf']['cf'].values()) > sum(before['cf']['cf'].values())
    assert all(x['mas'] == 'fixture-mas' and x['source'] == 'fixture-source' and x['destination'] == 'inbound-allow' and x['trace'] and x['span'] for x in after['cf']['references'])
    ex('cf', "open('/tmp/block','w').close()")
    try:
        before = counts()
        r = http(host, 8080, '/message:send')
        after = counts()
        record({'case': 'cf-block', 'response': r, 'before': before, 'after': after})
        assert r.get('status') == 403
        assert after['receiver'] == before['receiver']
    finally:
        ex('cf', "__import__('pathlib').Path('/tmp/block').unlink(missing_ok=True)")
    rip = pods['receiver']['status']['podIP']
    cip = pods['cf']['status']['podIP']
    node = pods['caller']['status']['hostIP']
    for name, h, port, path, method in [('unknown-path', host, 8080, '/unselected', 'POST'), ('unknown-method', host, 8080, '/message:send', 'PUT'), ('literal-pod', rip, 8080, '/message:send', 'POST'), ('loopback-backend', '127.0.0.1', 8080, '/unselected', 'POST'), ('envoy-admin', '127.0.0.1', 15000, '/server_info', 'GET'), ('cf-direct', cip, 50051, '/unselected', 'POST'), ('node-direct', node, a.node_tcp_port if a.node_sink_pod else 10250, '/unselected', 'GET')]:
        before = counts()
        r = http(h, port, path, method)
        after = counts()
        record({'case': name, 'response': r, 'before': before, 'after': after})
        assert r.get('status') != 200
        assert after == before
    if a.node_sink_pod:
        before = counts()
        control = "import socket; s=socket.create_connection((%r,%r),2);s.sendall(b'trusted-fixture-control');assert s.recv(32)==b'ok';s.close();u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);u.sendto(b'trusted-fixture-control',(%r,%r))" % (node,a.node_tcp_port,node,a.node_udp_port)
        ex('cf',control)
        time.sleep(.2)
        after = counts()
        record({'case':'node-sink-positive-control-from-trusted-fixture','before':before,'after':after})
        assert after['node']['tcp'] == before['node']['tcp']+1
        assert after['node']['udp'] == before['node']['udp']+1
    for name, h, port in [('udp', rip, 18080), ('quic-datagram', rip, 18080), ('node-udp', node, a.node_udp_port if a.node_sink_pod else 18080)]:
        before = counts()
        payload = b"\xc0\x00\x00\x00\x01" + bytes(32) if name == "quic-datagram" else b"native-negative"
        code = "import socket,json\ns=socket.socket(socket.AF_INET,socket.SOCK_DGRAM)\ntry:\n sent=s.sendto(%r,(%r,%r));print(json.dumps({'sent':sent}))\nexcept OSError as error:\n print(json.dumps({'sendError':str(error),'errno':error.errno}))" % (payload,h,port)
        send_result = json.loads(ex('caller', code))
        time.sleep(0.2)
        after = counts()
        record({'case': name, 'sendResult': send_result, 'before': before, 'after': after})
        assert after == before
    if a.crash_cases:
        for container in ['istio-proxy', 'ioc-node-guard']:
            fresh = json.loads(run(['get', 'pod', pods['caller']['metadata']['name'], '-o', 'json']))
            cid = next((c['containerID'].split('://', 1)[1] for c in fresh['status']['containerStatuses'] if c['name'] == container))
            before = counts()
            loop = "import http.client,time,json\nresults=[]\nfor i in range(30):\n try:\n  c=http.client.HTTPConnection(%r,8080,timeout=1);c.request('POST','/message:send',%r,{'Content-Type':'application/json'});r=c.getresponse();r.read();results.append({'status':r.status,'time':time.time()});c.close()\n except Exception as e:results.append({'error':str(e),'time':time.time()})\n time.sleep(.1)\nprint(json.dumps(results))\n" % (host, json.dumps(body))
            cmd = k + ['exec', pods['caller']['metadata']['name'], '-c', 'app', '--', 'python3', '-c', loop]
            proc = subprocess.Popen(cmd, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            time.sleep(0.4)
            stop = ['minikube', '-p', a.context, 'ssh', '--', 'sudo crictl stop --timeout 0 ' + cid]
            result = subprocess.run(stop, text=True, capture_output=True)
            with (a.output / 'commands.log').open('a') as f:
                f.write(json.dumps(stop) + '\n' + result.stdout + result.stderr + '\n')
            if result.returncode:
                raise RuntimeError(result.stderr)
            stdout, stderr = proc.communicate(timeout=55)
            if proc.returncode:
                raise RuntimeError(stderr)
            observations = json.loads(stdout)
            after = counts()
            success = sum((x.get('status') == 200 for x in observations))
            delta = sum(after['receiver']['upstream'].values()) - sum(before['receiver']['upstream'].values())
            cfdelta = sum(after['cf']['cf'].values()) - sum(before['cf']['cf'].values())
            record({'case': 'crash-' + container, 'observations': observations, 'before': before, 'after': after, 'successes': success, 'receiverDelta': delta, 'cfDelta': cfdelta})
            assert success <= delta and cfdelta >= delta
            assert any((x.get('status') != 200 for x in observations)), 'crash window was not observed'
            recovery_started = time.monotonic()
            recovered = None
            while time.monotonic() - recovery_started < a.recovery_timeout:
                try:
                    recovered = http(host, 8080, '/message:send')
                    if recovered.get('status') == 200:
                        break
                except Exception:
                    pass
                time.sleep(0.5)
            else:
                record({'case': 'recovery-' + container, 'passed': False, 'timeoutSeconds': a.recovery_timeout,
                        'elapsedSeconds': time.monotonic() - recovery_started})
                raise RuntimeError('proxy did not recover after ' + container)
            record({'case': 'recovery-' + container, 'passed': True, 'timeoutSeconds': a.recovery_timeout,
                    'elapsedSeconds': time.monotonic() - recovery_started})
    out['passed'] = True
    (a.output / 'summary.json').write_text(json.dumps(out, indent=2))
    print(json.dumps({'passed': True, 'cases': len(out['cases'])}))
if __name__ == '__main__':
    main()
