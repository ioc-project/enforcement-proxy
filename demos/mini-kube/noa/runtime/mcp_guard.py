# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Declare the qualified MCP loopback boundary and immutable loader placement."""
from copy import deepcopy

IMAGE = 'ioc-mcp-ingress-guard:dev'
SECURITY = {'allowPrivilegeEscalation': False, 'capabilities': {'drop': ['ALL']}}


# This is a local process-health check, not a network exception. Node guard
# deliberately denies application UID access to the private backend socket.
def listener_probe(address):
    return """import os
from pathlib import Path
proc = Path('/proc')
assert (proc / '1').stat().st_uid == os.geteuid(), 'Application PID 1 has a different owner'
listeners = set()
for row in (proc / 'net/tcp').read_text().splitlines()[1:]:
    fields = row.split()
    if len(fields) >= 10 and fields[1] == {!r} and fields[3] == '0A' and int(fields[7]) == os.geteuid():
        listeners.add('socket:[' + fields[9] + ']')
assert listeners, 'Expected application listener is absent'
owned = set()
for fd in (proc / '1/fd').iterdir():
    try:
        owned.add(os.readlink(fd))
    except OSError:
        pass
assert listeners & owned, 'Listener does not belong to the application PID 1'
""".format(address)


MCP_LISTENER_PROBE = listener_probe("0100007F:1F41")


def protect(values, adapter):
    workloads = values['workloads']
    for name, workload in workloads.items():
        if name.startswith('noa') and name != 'noa-ui':
            for container in workload['podSpec']['containers']:
                container.setdefault('securityContext', {}).update(deepcopy(SECURITY))
                if adapter == 'shadi' and name != 'noa-mcp':
                    for probe_name in ('startupProbe', 'readinessProbe', 'livenessProbe'):
                        probe = container.get(probe_name)
                        if probe:
                            for handler in ('httpGet', 'tcpSocket', 'grpc'):
                                probe.pop(handler, None)
                            probe['exec'] = {'command': ['/app/bin/python', '-c', listener_probe("00000000:1F40")]}
                            probe['timeoutSeconds'] = 5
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
    if adapter in ('envoy', 'shadi'):
        probe['exec']['command'][-1] = MCP_LISTENER_PROBE
        probe['timeoutSeconds'] = 5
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
