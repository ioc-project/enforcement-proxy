"""CF management UI and OXP analysis closure from CF Compose, without .env reads.

Public scripts/config in ../platform mirror ioc-scale-cf-deployment. Worker
secrets use a separately created Secret; no credential values enter Helm.
"""
import copy
import hashlib
import json
import os
import time
from pathlib import Path

DEMO = Path(__file__).resolve().parents[1]
NAMESPACE = 'ioc-noa-demo'
WORKERS = ('norm', 'embedding', 'mce', 'grouping', 'hierarchical-grouping', 'analysis', 'decision-block', 'stateful-eval')


def analysis_workers_enabled(env=None):
    env = os.environ if env is None else env
    setting = env.get('NOA_K8S_ANALYSIS_WORKERS', 'true').lower()
    if setting not in ('true', 'false'):
        raise ValueError('NOA_K8S_ANALYSIS_WORKERS must be true or false')
    return setting == 'true'


def image_sources(env=None):
    env = os.environ if env is None else env
    registry = env.get('OXP_REGISTRY') or 'ghcr.io/cisco-eti/oxp/container-images'
    tag = env.get('OXP_IMG_TAG') or 'latest'
    images = {'oxp-' + name: f'{registry}/oxp-worker-{name}:{tag}' for name in WORKERS if analysis_workers_enabled(env)}
    images.update({'rabbitmq': 'rabbitmq:3-management',
                   'mgmt-ui': f"{env.get('CF_REGISTRY') or 'ghcr.io/cisco-eti'}/ioc-scale-cf-ui:{env.get('CF_UI_TAG') or 'latest'}"})
    return {key: env.get('NOA_K8S_IMAGE_' + key.upper().replace('-', '_')) or image for key, image in images.items()}


def _env(values):
    return [{'name': name, 'value': str(value)} for name, value in values.items()]


def _secret(name, key):
    return {'name': name, 'valueFrom': {'secretKeyRef': {'name': 'demo-credentials', 'key': key}}}


def _object(kind, name, namespace=NAMESPACE, **fields):
    return {'apiVersion': 'apps/v1' if kind == 'Deployment' else 'batch/v1' if kind == 'Job' else 'v1',
            'kind': kind, 'metadata': {'name': name, 'namespace': namespace,
            'labels': {'ioc.cisco.com/demo': 'noa-minikube', 'app.kubernetes.io/managed-by': 'Helm'}}, **fields}


def _pod(container, worker=False, volumes=None):
    pod = {'enableServiceLinks': False, 'containers': [container], 'volumes': volumes or []}
    # Upstream claris workers are amd64-only, as in Compose. An arm64 node
    # needs amd64 emulation configured in its container runtime (Docker Desktop
    # local profile). A selector would prevent that supported local setup.
    return pod


def _template(name, pod):
    return {'metadata': {'labels': {'app': name, 'ioc.cisco.com/demo': 'noa-minikube'},
                         'annotations': {'sidecar.istio.io/inject': 'false'}}, 'spec': pod}


def _deployment(name, container, worker=False, volumes=None):
    return _object('Deployment', name, spec={'replicas': 1, 'selector': {'matchLabels': {'app': name}},
                   'template': _template(name, _pod(container, worker, volumes))})


def _container(image, env):
    return {'name': 'app', 'image': image, 'imagePullPolicy': 'IfNotPresent', 'env': env,
            'resources': {'requests': {'cpu': '25m', 'memory': '64Mi'}, 'limits': {'cpu': '1', 'memory': '1Gi'}}}


def _service(name, ports):
    return _object('Service', name, spec={'selector': {'app': name}, 'ports': [
        {'name': 'tcp-' + str(port), 'port': port, 'targetPort': port} for port in ports]})


def _mce_config(env):
    selected = env.get('MCE_CONFIG_FILE')
    if not selected:
        return (DEMO / 'platform/mce_config.yaml').read_text()
    path = Path(selected).expanduser()
    if not path.is_absolute():
        cf_root = Path(env.get('DEMO_CFN_DEPLOYMENT_ROOT') or DEMO.parents[2].parent / 'ioc-scale-cf-deployment')
        path = cf_root / path
    if not path.is_file():
        raise FileNotFoundError('MCE_CONFIG_FILE does not name a file: ' + str(path))
    return path.read_text()


def values(images=None, env=None):
    """Supplemental Helm values; only allowlisted public environment is used."""
    env = os.environ if env is None else env
    refs = image_sources(env)
    refs.update(images or {})
    configs = {name: (DEMO / 'platform' / name).read_text() for name in (
        'mce_config.yaml', 'clickhouse-rabbitmq-config.xml', 'init-oxp-clickhouse.sql',
        'init-oxp-clickhouse.sh', 'init-oxp-rabbitmq.sh')}
    configs['mce_config.yaml'] = _mce_config(env)
    objects = [_object('ConfigMap', 'demo-platform-configs', data=configs)]
    rabbit_env = _env({'RABBITMQ_HOST': 'rabbitmq', 'RABBITMQ_PORT': 5672}) + [
        _secret('RABBITMQ_USER', 'rabbitmq-user'), _secret('RABBITMQ_PASSWORD', 'rabbitmq-password')]
    ch_env = _env({'CLICKHOUSE_HOST': 'clickhouse-server', 'CLICKHOUSE_PORT': 8123}) + [
        _secret('CLICKHOUSE_USERNAME', 'ch-user'), _secret('CLICKHOUSE_PASSWORD', 'ch-password')]
    rabbit = _container(refs['rabbitmq'], [_secret('RABBITMQ_DEFAULT_USER', 'rabbitmq-user'), _secret('RABBITMQ_DEFAULT_PASS', 'rabbitmq-password')])
    rabbit['env'] += _env({'RABBITMQ_HOST': '127.0.0.1', 'RABBITMQ_MANAGEMENT_PORT': 15672}) + [
        _secret('RABBITMQ_USER', 'rabbitmq-user'), _secret('RABBITMQ_PASSWORD', 'rabbitmq-password')]
    rabbit['volumeMounts'] = [{'name': 'platform-configs', 'mountPath': '/scripts', 'readOnly': True}]
    if analysis_workers_enabled(env):
        rabbit['lifecycle'] = {'postStart': {'exec': {'command': ['sh', '/scripts/init-oxp-rabbitmq.sh']}}}
    rabbit['ports'] = [{'containerPort': port} for port in (5672, 15672)]
    rabbit['readinessProbe'] = {'exec': {'command': ['rabbitmq-diagnostics', '-q', 'ping']}, 'periodSeconds': 5, 'timeoutSeconds': 5}
    rabbit['startupProbe'] = {'exec': {'command': ['rabbitmq-diagnostics', '-q', 'ping']}, 'periodSeconds': 5, 'timeoutSeconds': 5, 'failureThreshold': 60}
    broker = _deployment('rabbitmq', rabbit, volumes=[{'name': 'platform-configs', 'configMap': {'name': 'demo-platform-configs'}}])
    broker['spec']['strategy'] = {'type': 'Recreate'}
    broker['spec']['template']['metadata']['annotations']['ioc.cisco.com/bridge-config-sha256'] = hashlib.sha256(configs['init-oxp-rabbitmq.sh'].encode()).hexdigest()
    objects += [broker, _service('rabbitmq', (5672, 15672))]
    ui = _container(refs['mgmt-ui'], _env({'NODE_ENV': 'production', 'PORT': 9001,
        'CFN_UI_API_BASE_URL': 'http://ioc-scale-cf-mgmt-svc:9000',
        'NEXT_PUBLIC_CFN_UI_API_BASE_URL': env.get('NEXT_PUBLIC_CFN_UI_API_BASE_URL') or 'http://127.0.0.1:' + str(env.get('MGMT_PORT') or 9000),
        'NEXTAUTH_URL': env.get('NEXTAUTH_URL') or 'http://127.0.0.1:' + str(env.get('CF_UI_PORT') or 9001)}) + [_secret('NEXTAUTH_SECRET', 'nextauth-secret')])
    ui['ports'] = [{'containerPort': 9001}]
    ui['readinessProbe'] = {'tcpSocket': {'port': 9001}, 'periodSeconds': 5}
    objects += [_deployment('ioc-scale-cf-mgmt-plane-ui', ui), _service('ioc-scale-cf-mgmt-plane-ui', (9001,))]
    model = env.get('EMBEDDING_MODEL') or 'azure/text-embedding-3-small'
    concurrency = {'norm': 64, 'embedding': 16, 'mce': 16, 'grouping': 16, 'hierarchical-grouping': 1, 'analysis': 3, 'decision-block': 8, 'stateful-eval': 8}
    volume = [{'name': 'platform-configs', 'configMap': {'name': 'demo-platform-configs'}}, {'name': 'worker-env-file', 'emptyDir': {}}]
    for name in WORKERS if analysis_workers_enabled(env) else ():
        public = {'HOME': '/claris', 'MPLCONFIGDIR': '/claris/.config/matplotlib',
            'API_BASE_URL': 'http://oxp-api:8000', 'NEO4J_HOST': 'neo4j:7687', 'NEO4J_URI': 'bolt://neo4j:7687',
            'NEO4J_USERNAME': 'neo4j', 'UV_LINK_MODE': 'copy', 'UV_PROJECT_ENVIRONMENT': '/opt/venv', 'PYTHONUNBUFFERED': 1,
            'MAX_INFLIGHT_MESSAGES': env.get(name.upper().replace('-', '_') + '_MAX_INFLIGHT_MESSAGES') or concurrency[name]}
        # The optional external MLflow endpoint is inherited only when set.
        if env.get('MLFLOW_HOST') and env.get('MLFLOW_PORT'):
            public['MLFLOW_TRACKING_URI'] = f"http://{env['MLFLOW_HOST']}:{env['MLFLOW_PORT']}"
        options = {'embedding': {'EMBEDDING_OUTPUT_QUEUE': 'new_session_to_grouping,new_session_embedding_to_decision_block'},
                   'mce': {'MCE_INPUT_QUEUE': 'new_session_to_mce', 'MCE_OUTPUT_QUEUE': 'new_session_to_grouping'},
                   'grouping': {'GROUPING_INPUT_QUEUE': 'new_session_to_grouping'},
                   'analysis': {'ANALYSIS_INPUT_QUEUE': 'new_session_to_analysis', 'ANOMALY_CONFIG_FILE': '',
                                'CONSISTENCY_CONFIG_FILE': '', 'NORMAL_BEHAVIOUR_CONFIG_FILE': ''},
                   'decision-block': {'DB_INPUT_QUEUE': 'new_session_embedding_to_decision_block', 'DB_NSEVAL_OUTPUT_Q': 'new_session_to_nseval', 'DB_STATEFUL_OUTPUT_Q': 'new_session_to_stateful_eval'},
                   'stateful-eval': {'STATEFUL_EVAL_INPUT_QUEUE': 'new_session_to_stateful_eval'}}.get(name, {})
        public.update({key: env.get(key) or default for key, default in options.items()})
        container = _container(refs['oxp-' + name], _env(public) + rabbit_env + ch_env + [_secret('NEO4J_PASSWORD', 'neo4j-password')])
        container['envFrom'] = [{'secretRef': {'name': 'demo-worker-env', 'optional': True}}]
        container['volumeMounts'] = [{'name': 'platform-configs', 'mountPath': '/claris/mce_config.yaml', 'subPath': 'mce_config.yaml', 'readOnly': True},
                                     {'name': 'worker-env-file', 'mountPath': '/app/workflows/.env', 'subPath': '.env'}]
        args = {'norm': ['--max-sessions', '-1'], 'mce': ['--config-file', '/claris/mce_config.yaml'],
                'embedding': ['--embedder-type', 'OpenAIEmbedder', '--embedding-model', model]}
        if name in ('grouping', 'hierarchical-grouping', 'analysis'):
            container['args'] = ['--embedding-model', model]
        elif name in args:
            container['args'] = args[name]
        deployment = _deployment(name, container, worker=True, volumes=copy.deepcopy(volume))
        # ConfigMap subPath mounts retain their startup contents. A config
        # change must replace worker Pods to pick up the selected MCE file.
        deployment['spec']['template']['metadata']['annotations']['ioc.cisco.com/mce-config-sha256'] = hashlib.sha256(configs['mce_config.yaml'].encode()).hexdigest()
        # Mirror Compose's /dev/null bind without replacing the image's entrypoint.
        deployment['spec']['template']['spec']['initContainers'] = [{
            'name': 'empty-env-file', 'image': refs['rabbitmq'], 'command': ['sh', '-c', 'touch /worker/.env'],
            'volumeMounts': [{'name': 'worker-env-file', 'mountPath': '/worker'}]}]
        objects.append(deployment)
    for kind, image, job_env in (('clickhouse', refs.get('clickhouse', 'clickhouse/clickhouse-server:24.8'), ch_env + _env({'CLICKHOUSE_NATIVE_PORT': 9000, 'OXP_INIT_DELAY_SECONDS': 5})),
                                 ('rabbitmq', refs['rabbitmq'], rabbit_env + _env({'RABBITMQ_MANAGEMENT_PORT': 15672}))):
        name = 'oxp-' + kind + '-init'
        container = _container(image, job_env)
        container.update({'command': ['/bin/sh', '/scripts/init-oxp-' + kind + '.sh'],
                          'volumeMounts': [{'name': 'platform-configs', 'mountPath': '/scripts', 'readOnly': True}]})
        pod = _pod(container, volumes=[volume[0]])
        pod['restartPolicy'] = 'OnFailure'
        digest = hashlib.sha256(json.dumps({'pod': pod, 'configs': configs}, sort_keys=True).encode()).hexdigest()[:10]
        job_spec = {'backoffLimit': 2, 'activeDeadlineSeconds': 900, 'template': _template(name, pod)}
        if kind == 'rabbitmq' and not analysis_workers_enabled(env):
            # norm declares the queue. Keep its binding Job suspended when
            # workers are explicitly omitted, without guessing queue options.
            job_spec['suspend'] = True
        objects.append(_object('Job', name + '-' + digest, spec=job_spec))
    # Add the broker credential config to the existing ClickHouse workload.
    clickhouse = copy.deepcopy(json.loads((DEMO / 'helm/values.yaml').read_text())['workloads']['clickhouse-server'])
    pod = clickhouse['podSpec']
    pod['containers'][0]['env'] += rabbit_env
    pod['containers'][0]['volumeMounts'].append({'name': 'platform-configs', 'mountPath': '/etc/clickhouse-server/config.d/rabbitmq.xml', 'subPath': 'clickhouse-rabbitmq-config.xml', 'readOnly': True})
    pod['volumes'].append(volume[0])
    oxp = copy.deepcopy(json.loads((DEMO / 'helm/values.yaml').read_text())['workloads']['oxp-api'])
    oxp['podSpec']['containers'][0]['env'] += rabbit_env
    oxp['podSpec']['containers'][0]['envFrom'] = [{'secretRef': {'name': 'demo-worker-env', 'optional': True}}]
    return {'platformObjects': objects, 'workloads': {'clickhouse-server': clickhouse, 'oxp-api': oxp}, 'images': image_sources(env)}


def initialize(cluster, images=None, env=None):
    """Wait for upstream bridge initialization; workers have no healthcheck."""
    cluster.wait('rabbitmq')
    for kind in ('clickhouse', 'rabbitmq'):
        job = next(o for o in values(images, env)['platformObjects'] if o['kind'] == 'Job' and o['metadata']['name'].startswith('oxp-' + kind + '-init-'))
        if job['spec'].get('suspend'):
            continue
        deadline = time.monotonic() + 900
        while True:
            live = json.loads(cluster.kubectl('-n', NAMESPACE, 'get', 'job', job['metadata']['name'], '-o', 'json', '--request-timeout=10s'))
            conditions = live.get('status', {}).get('conditions', [])
            if any(c['type'] == 'Complete' and c['status'] == 'True' for c in conditions):
                break
            if any(c['type'] == 'Failed' and c['status'] == 'True' for c in conditions):
                raise RuntimeError('Platform initialization job failed: ' + job['metadata']['name'])
            if time.monotonic() >= deadline:
                raise RuntimeError('Platform initialization job timed out: ' + job['metadata']['name'])
            time.sleep(2)
    cluster.wait('ioc-scale-cf-mgmt-plane-ui')
