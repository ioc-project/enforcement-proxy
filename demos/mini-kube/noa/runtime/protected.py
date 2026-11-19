# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Dedicated, isolated application Pods for controller-owned per-Pod admission."""
import json
from urllib.parse import urlsplit, urlunsplit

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
        # Inspection happens inside the protected path; Envoy verifies upstream TLS.
        tls = {}
        for container in pod.get('containers', []):
            for setting in container.get('env', []):
                if setting['name'] not in ('AI_GATEWAY_BASE_URL', 'OPENAI_BASE_URL'):
                    continue
                original = setting.get('value', '')
                endpoint = urlsplit(original)
                if endpoint.scheme == 'https':
                    if not endpoint.hostname or endpoint.username or endpoint.password or endpoint.query or endpoint.fragment:
                        raise ValueError('provider TLS requires a public HTTPS URL without credentials, query or fragment')
                    tls[setting['name']] = original
                    setting['value'] = urlunsplit(('http', endpoint.hostname, endpoint.path, '', ''))
        if tls:
            workload.setdefault('podAnnotations', {})['ioc.cisco.com/provider-tls-origination'] = json.dumps(tls, sort_keys=True)

        pod.update(serviceAccountName=name, automountServiceAccountToken=False)
        for container in pod.get('containers', []) + pod.get('initContainers', []):
            if container['name'] == 'mcp-ingress-guard':
                continue
            container['securityContext'] = {'runAsUser': 10001, 'runAsGroup': 10001, 'runAsNonRoot': True,
                                            'allowPrivilegeEscalation': False,
                                            'capabilities': {'drop': ['ALL']}}
