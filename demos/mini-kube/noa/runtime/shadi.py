# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Application-owned NOA host integration facts; the operator owns transport setup."""
from copy import deepcopy
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[4]
DEMO = Path(__file__).resolve().parents[1]
NAMESPACE = 'ioc-noa-demo'
IMAGES = {'shadi-mas': 'ioc-noa-mini-kube-shadi-mas:dev', 'shadi-host': 'ioc-noa-mini-kube-shadi-host:dev',
          'shadi-verifier': 'ioc-noa-mini-kube-shadi-verifier:dev', 'slim-mcp-host': 'ioc-noa-mini-kube-slim-mcp-host:dev'}
MCP_TOOLS = {'noa-schedule-agent': ['list_schedule_documents', 'read_schedule_document'],
             'noa-itinerary-agent': ['query_graph_database', 'calculate'],
             'noa-concierge-agent': ['list_concierge_documents', 'read_concierge_document', 'calculate']}
SECURITY = {'allowPrivilegeEscalation': False, 'readOnlyRootFilesystem': True,
            'capabilities': {'drop': ['ALL']}}


def build_inputs(mas_image):
    return {
        'shadi-mas': {'context': DEMO / 'application',
                      'dockerfile': DEMO / 'application/Dockerfile',
                      'args': ['--target', 'shadi', '--pull', '--build-arg', 'MAS_IMAGE=' + mas_image]},
        'shadi-host': {'context': ROOT, 'dockerfile': ROOT / 'deployments/docker/Dockerfile.ioc-shadi-host', 'args': []},
        'shadi-verifier': {'context': ROOT, 'dockerfile': ROOT / 'deployments/docker/Dockerfile.ioc-shadi-verifier', 'args': []},
        'slim-mcp-host': {'context': ROOT, 'dockerfile': ROOT / 'deployments/docker/Dockerfile.ioc-slim-mcp-host', 'args': []},
    }


def values_overlay(base_values, images=None, namespace=NAMESPACE):
    result = deepcopy(base_values)
    resolved = {**IMAGES, **(images or {})}
    result.setdefault('images', {}).update({key: resolved[key] for key in IMAGES})
    workloads = result['workloads']
    roles = [('noa', 'ingress'), ('noa-moderator', 'moderator'),
             *((name, name.removeprefix('noa-').replace('-', '_')) for name in MCP_TOOLS)]
    for name, role in roles:
        workload = workloads[name]
        workload.update(imageKey='shadi-mas', adoptable=False)
        pod = workload['podSpec']
        pod.update(serviceAccountName=name, automountServiceAccountToken=False,
                   securityContext={'fsGroup': 65532, 'runAsUser': 10001,
                                    'runAsGroup': 10001, 'runAsNonRoot': True})
        app = pod['containers'][0]
        app['command'] = ['/app/bin/python', '-m', 'noa_demo.shadi']
        app.pop('args', None)
        if role == 'ingress':
            workload['servicePorts'] = [{'name': 'http', 'port': 8000, 'targetPort': 18080}]

        obsolete = {'AGENT_ROLE', 'A2A_TRANSPORT', 'A2A_HTTP_URLS', 'NOA_ROLE', 'OXP_API_URL',
                    'NOA_DECISION_TIMEOUT', 'MCP_SERVER_URL', 'MCP_CONTROL_URL', 'NOA_MODERATOR_URL'}
        app['env'] = [entry for entry in app.get('env', []) if entry['name'] not in obsolete]
        facts = {'NOA_ROLE': role, 'OXP_API_URL': 'http://ioc-analytics-api:8000', 'NOA_DECISION_TIMEOUT': '2s'}
        if role == 'ingress':
            facts.update(SHADI_HOST_SERVICE='noa-caller-host', SHADI_PUBLIC_INGRESS_PORT='8000',
                         OTLP_HTTP_ENDPOINT='${OTLP_HTTP_ENDPOINT:-http://otel-collector:4318}',
                         A2A_HTTP_URLS=json.dumps({'planner': 'http://noa-moderator:8000/shadi/ask'}))
        elif role == 'moderator':
            facts.update(SHADI_HOST_SERVICE='noa-moderator-host', SHADI_RECEIVER_SERVICE='noa-planner-host',
                         A2A_HTTP_URLS=json.dumps({target.removeprefix('noa-').replace('-', '_'):
                             'http://' + target + ':8000/shadi/execute' for target in MCP_TOOLS}))
        else:
            facts.update(SHADI_HOST_SERVICE=name + '-host', SHADI_MCP_HOST_SERVICE=name + '-mcp',
                         SHADI_MCP_TOOLS=json.dumps(MCP_TOOLS[name]), MCP_SERVER_URL='http://noa-mcp:8001/mcp')
        app['env'].extend({'name': key, 'value': value} for key, value in facts.items())
        app['securityContext'] = deepcopy(SECURITY)
        app['volumeMounts'] = [{'name': 'demo-state', 'mountPath': '/demo-state', 'readOnly': True},
                              {'name': 'tmp', 'mountPath': '/tmp'}]
        pod['volumes'] = [{'name': 'demo-state', 'configMap': {'name': 'demo-state'}}, {'name': 'tmp', 'emptyDir': {}}]
    workloads['noa-mcp']['imageKey'] = 'shadi-mas'
    tools = workloads['noa-mcp']['podSpec']
    tools['containers'][0]['command'] = ['/app/bin/python', '-m', 'noa_demo.shadi_mcp']
    tools.update(serviceAccountName='noa-mcp', automountServiceAccountToken=False, securityContext={'runAsUser':10001, 'runAsGroup':10001, 'runAsNonRoot':True, 'fsGroup':65532})
    tools['containers'][0]['env'].append({'name': 'SHADI_MCP_HOST_SERVICE', 'value': 'noa-mcp-host'})
    # Host/verifier containers, private IPC, credentials, peer membership and
    # physical generation gates are all materialized by the shared controller.
    return result
