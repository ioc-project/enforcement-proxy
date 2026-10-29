"""Protected NOA workload identities; grants are deliberately per admitted Pod."""
import json

WORKLOADS = ('noa', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent')
NAMESPACE = 'ioc-noa-demo'


def enabled(env):
    value = env.get('NOA_K8S_PROTECTED_LOCAL', 'false')
    if value not in ('true', 'false'):
        raise ValueError('NOA_K8S_PROTECTED_LOCAL must be true or false')
    if value == 'true' and (env.get('DEMO_ADAPTER', 'envoy') != 'envoy' or env.get('NOA_K8S_JOURNAL_TLS') != 'true'):
        raise ValueError('protected local NOA requires Envoy and NOA_K8S_JOURNAL_TLS=true')
    return value == 'true'


def identity(cluster, mas_id):
    deployment = json.loads(cluster.kubectl('-n', NAMESPACE, 'get', 'deployment/noa', '-o', 'json'))
    return {'mas_id': mas_id, 'source_agent_id': 'noa-moderator', 'namespace': NAMESPACE,
            'service_account': 'noa', 'deployment_uid': deployment['metadata']['uid']}


def configure(values, env):
    values['protectedLocal'] = enabled(env)
    if not values['protectedLocal']:
        return
    for name in WORKLOADS:
        workload = values['workloads'][name]
        workload['adoptable'] = True
        pod = workload['podSpec']
        pod.update(serviceAccountName=name, automountServiceAccountToken=False)
        for container in pod.get('containers', []) + pod.get('initContainers', []):
            container['securityContext'] = {'allowPrivilegeEscalation': False,
                                            'capabilities': {'drop': ['ALL']}}


def revoke(cluster):
    """Stop old senders before revocation; projected ConfigMaps refresh later."""
    import time
    for name in ('noa-ui', 'noa'):
        if cluster.kubectl('-n', NAMESPACE, 'get', 'deployment/' + name, '-o', 'name', '--ignore-not-found').strip():
            cluster.kubectl('-n', NAMESPACE, 'scale', 'deployment/' + name, '--replicas=0')
    deadline = time.monotonic() + 180
    while json.loads(cluster.kubectl('-n', NAMESPACE, 'get', 'pods', '-l', 'app=noa', '-o', 'json'))['items']:
        if time.monotonic() >= deadline:
            raise RuntimeError('previous moderator Pods did not stop; no configuration changed')
        time.sleep(2)
    if cluster.kubectl('-n', 'ioc-noa-operator', 'get', 'configmap/noa-profile', '-o', 'name', '--ignore-not-found').strip():
        cluster.kubectl('-n', 'ioc-noa-operator', 'patch', 'configmap/noa-profile', '--type=merge',
                        '--patch', json.dumps({'data': {'noa.local-workload.json': None}}))


def approve(cluster):
    """Administrator activation after inspecting CNI/network/TLS protections.

    The caller attests that this profile's network policies are enforced. The
    operator independently checks admitted artifacts, ownership and active filters.
    No rollout, replacement Pod or future replica inherits these grants.
    """
    cni = json.loads(cluster.kubectl('-n', 'istio-system', 'get', 'daemonset/istio-cni-node', '-o', 'json'))
    status = cni.get('status', {})
    if not status.get('desiredNumberScheduled') or status.get('numberReady') != status['desiredNumberScheduled']:
        raise RuntimeError('Istio CNI is not ready')
    calico = json.loads(cluster.kubectl('-n', 'kube-system', 'get', 'daemonset/calico-node', '-o', 'json'))
    calico_status = calico.get('status', {})
    if not calico_status.get('desiredNumberScheduled') or calico_status.get('numberReady') != calico_status['desiredNumberScheduled']:
        raise RuntimeError('Calico network policy enforcement is not ready')
    for name in WORKLOADS:
        cluster.kubectl('-n', NAMESPACE, 'get', 'networkpolicy/' + name + '-ingress', '-o', 'name')
    cluster.kubectl('-n', NAMESPACE, 'get', 'networkpolicy/noa-egress', '-o', 'name')
    for name in WORKLOADS[1:]:
        rule = json.loads(cluster.kubectl('-n', NAMESPACE, 'get', 'destinationrule/' + name, '-o', 'json'))
        tls = rule['spec']['trafficPolicy']['tls']
        if tls != {'mode': 'ISTIO_MUTUAL', 'subjectAltNames': ['spiffe://cluster.local/ns/' + NAMESPACE + '/sa/' + name]}:
            raise RuntimeError('unexpected upstream TLS binding: ' + name)
    bindings = json.loads(cluster.kubectl('-n', NAMESPACE, 'get', 'mediationbindings', '-o', 'json'))['items']
    binding = next(b for b in bindings if b['spec']['workloadName'] == 'noa' and b['spec']['profileName'] == 'noa-profile')
    for kind in ('DeploymentPatched',):
        if not any(c['type'] == kind and c['status'] == 'True' and c.get('observedGeneration') == binding['metadata']['generation']
                   for c in binding.get('status', {}).get('conditions', [])):
            raise RuntimeError('current moderator deployment is not patched')
    pods = json.loads(cluster.kubectl('-n', NAMESPACE, 'get', 'pods', '-l', 'app=noa', '-o', 'json'))['items']
    grants = {}
    for pod in pods:
        if pod['metadata'].get('deletionTimestamp') or pod['spec']['serviceAccountName'] != 'noa':
            raise RuntimeError('moderator Pod is not current')
        if any(c['name'] == 'istio-init' for c in pod['spec'].get('initContainers', [])):
            raise RuntimeError('Pod iptables init cannot qualify local identity')
        if pod['metadata'].get('annotations', {}).get('ioc.cisco.com/configuration-hash') != binding['spec']['configurationHash']:
            raise RuntimeError('moderator Pod hash differs from current binding')
        grants[pod['metadata']['uid']] = [p['ip'] for p in pod['status']['podIPs']]
    if not grants:
        raise RuntimeError('no admitted moderator Pods to approve')
    document = {'binding_uid': binding['metadata']['uid'], 'configuration_hash': binding['spec']['configurationHash'],
                'identity': identity(cluster, binding['spec']['masName']), 'pods': grants}
    cluster.kubectl('-n', 'ioc-noa-operator', 'patch', 'configmap/noa-profile', '--type=merge',
                    '--patch', json.dumps({'data': {'noa.local-workload.json': json.dumps(document)}}))
    import time
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        projected = json.loads(cluster.kubectl('-n', NAMESPACE, 'get',
                               'configmap/' + binding['metadata']['name'] + '-profile', '-o', 'json'))
        raw = projected['data'].get('local-workload.json', '{}')
        if json.loads(raw) == document:
            mounted = [json.loads(cluster.kubectl('-n', NAMESPACE, 'exec', pod['metadata']['name'],
                        '-c', 'istio-proxy', '--', 'cat', '/etc/sidecar/profile/local-workload.json')) for pod in pods]
            if all(value == document for value in mounted):
                return document
        time.sleep(2)
    raise RuntimeError('operator did not accept/project the requested local grants; inspect the binding conditions')
