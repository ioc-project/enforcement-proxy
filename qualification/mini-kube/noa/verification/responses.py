# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Qualify real NOA response delivery with native Kubernetes transport."""
import json
from pathlib import Path
import sys
import uuid

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / 'scripts/qualification'))
from check_cf_contract import audit_records
from noa_response_gates import CLIENT, qualify
from . import identities as identity
from .verify import execution_counters

names = identity.names


def verify(cluster, root, namespace, request):
    identities = identity.load('envoy', namespace)
    out = root / 'integration-results' / ('noa-mini-kube-response-gates-' + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {'passed': False, 'cases': []}
    deployment = 'deployment/' + names.deployment('ioc-scale-cf-demo-ce')

    def images():
        value = json.loads(cluster.kubectl('-n', namespace, 'get', deployment, '-o', 'json'))
        pods = json.loads(cluster.kubectl('-n', namespace, 'get', 'pods',
                                         '-l', 'app=ioc-scale-cf-demo-ce', '-o', 'json'))
        running = sorted({c['imageID'] for pod in pods['items']
                          for c in pod.get('status', {}).get('containerStatuses', []) if c.get('imageID')})
        assert running, 'Running CE image identity is missing'
        return {'declared': {c['name']: c['image'] for c in value['spec']['template']['spec']['containers']},
                'running': running}

    def read_policy():
        config = json.loads(cluster.kubectl('-n', namespace, 'get', 'configmap/demo-configs', '-o', 'json'))
        return config['data']['config.json']

    def write_policy(value):
        cluster.kubectl('-n', namespace, 'patch', 'configmap/demo-configs', '--type=merge',
                        '-p', json.dumps({'data': {'config.json': value}}))

    def restart():
        cluster.kubectl('-n', namespace, 'rollout', 'restart', deployment)
        cluster.wait('ioc-scale-cf-demo-ce')

    def counter():
        return execution_counters(cluster, namespace, ('noa-schedule-agent',))['schedule-agent']

    def invoke(question):
        # Run the real SDK client in its canonical moderator process environment.
        raw = cluster.kubectl('-n', namespace, 'exec', '-i',
                              'deployment/' + names.deployment('noa-moderator'), '-c', 'app',
                              '--', '/app/bin/python', '-', question, data=CLIENT)
        return json.loads(raw.strip().splitlines()[-1])

    evidence['ce_image_before'] = images()
    try:
        with cluster.forward('ioc-scale-cfn-svc', 9002, namespace) as cfn:
            qualify(identities, read_policy, write_policy, restart, counter, invoke,
                    lambda: audit_records(request, cfn), evidence, expected_hops=2)
    finally:
        evidence['ce_image_after'] = images()
        unchanged = evidence['ce_image_before'] == evidence['ce_image_after']
        evidence['passed'] = evidence['passed'] and unchanged
        (out / 'evidence.json').write_text(json.dumps(evidence, indent=2) + '\n')
        print('Evidence:', out / 'evidence.json', flush=True)
        assert unchanged, 'CE image changed'
    return evidence
