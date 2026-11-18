# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Dedicated, isolated application Pods for controller-owned per-Pod admission."""
CALLERS = ('noa', 'noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent')
WORKLOADS = ('noa', 'noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp')
NAMESPACE = 'ioc-noa-demo'


def enabled(env):
    return env.get('DEMO_ADAPTER', 'envoy') == 'envoy'


def configure(values, env):
    values['protectedLocal'] = enabled(env)
    if not values['protectedLocal']:
        return
    # The UI reaches this routing-only caller before its mediated business calls.
    values['workloads']['noa'].setdefault('podAnnotations', {})['ioc.cisco.com/public-ingress'] = (
        '[{"method":"POST","path":"/ask","port":8000}]')
    for name in WORKLOADS:
        workload = values['workloads'][name]
        workload['adoptable'] = True
        pod = workload['podSpec']
        pod.update(serviceAccountName=name, automountServiceAccountToken=False)
        for container in pod.get('containers', []) + pod.get('initContainers', []):
            if container['name'] == 'mcp-ingress-guard':
                continue
            container['securityContext'] = {'runAsUser': 10001, 'runAsGroup': 10001, 'runAsNonRoot': True,
                                            'allowPrivilegeEscalation': False,
                                            'capabilities': {'drop': ['ALL']}}
