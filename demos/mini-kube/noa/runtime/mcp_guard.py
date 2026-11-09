# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Declare the qualified MCP loopback boundary and immutable loader placement."""
from copy import deepcopy

IMAGE = 'ioc-mcp-ingress-guard:dev'
SECURITY = {'allowPrivilegeEscalation': False, 'capabilities': {'drop': ['ALL']}}


def protect(values, adapter):
    workloads = values['workloads']
    for name, workload in workloads.items():
        if name.startswith('noa') and name != 'noa-ui':
            for container in workload['podSpec']['containers']:
                container.setdefault('securityContext', {}).update(deepcopy(SECURITY))
    workload = workloads['noa-mcp']
    workload['adoptable'] = adapter == 'envoy'
    workload['servicePorts'] = [{'name': 'http-mcp', 'port': 8001, 'targetPort': 8002 if adapter == 'envoy' else 8001}]
    pod = workload['podSpec']
    pod.update(serviceAccountName='noa-mcp', automountServiceAccountToken=False)
    backend = pod['containers'][0]
    for entry in backend['env']:
        if entry['name'] == 'MCP_SERVER_HOST':
            entry['value'] = '127.0.0.1'
    if adapter == 'envoy':
        backend['env'].append({'name': 'MCP_INGRESS_PORT', 'value': '8002'})
    backend['ports'] = [{'name': 'http-mcp', 'containerPort': 8002 if adapter == 'envoy' else 8001}]
    probe = {'exec': {'command': ['/app/bin/python', '-c', "import socket; socket.create_connection(('127.0.0.1',8001),timeout=2).close()"]}, 'periodSeconds': 3, 'failureThreshold': 60}
    backend['readinessProbe'] = deepcopy(probe)
    backend['livenessProbe'] = dict(deepcopy(probe), initialDelaySeconds=30)
    if adapter == 'shadi':
        return values
    guard_image = values['images'].setdefault('mcp-guard', IMAGE)
    pod.setdefault('initContainers', []).insert(0, {
        'name': 'mcp-ingress-guard', 'image': guard_image, 'imagePullPolicy': 'IfNotPresent',
        'securityContext': {'runAsUser': 0, 'runAsNonRoot': False, 'allowPrivilegeEscalation': False,
                            'capabilities': {'drop': ['ALL'], 'add': ['NET_ADMIN', 'BPF']},
                            'seccompProfile': {'type': 'Unconfined'}, 'appArmorProfile': {'type': 'Unconfined'}},
        'resources': {'requests': {'cpu': '10m', 'memory': '16Mi'}, 'limits': {'cpu': '1', 'memory': '64Mi'}}})
    return values
