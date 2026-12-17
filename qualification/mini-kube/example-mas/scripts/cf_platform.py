# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Public selectors and initialization waits for the Helm-owned CF/SCOPE platform."""
import os
import time
import json

NAMESPACE = 'ioc-example-mas-demo'
WORKERS = ('norm',)


def analysis_workers_enabled(env=None):
    """Compatibility switch: now controls only the normalization worker."""
    env = os.environ if env is None else env
    setting = env.get('EXAMPLE_K8S_ANALYSIS_WORKERS', 'true').lower()
    if setting not in ('true', 'false'):
        raise ValueError('EXAMPLE_K8S_ANALYSIS_WORKERS must be true or false')
    return setting == 'true'


def image_sources(env=None):
    env = os.environ if env is None else env
    registry = (env.get('SCOPE_REGISTRY') or 'ghcr.io/ioc-project/container-images').rstrip('/')
    images = {'scope-norm': f"{registry}/scope-norm-worker:{env.get('SCOPE_IMG_TAG') or 'latest'}"}
    if not analysis_workers_enabled(env):
        images.clear()
    images.update({'rabbitmq': 'rabbitmq:3-management',
                   'mgmt-ui': f"{env.get('CF_REGISTRY') or 'ghcr.io/ioc-project'}/ioc-scale-cf-ui:{env.get('CF_UI_TAG') or 'latest'}"})
    return {key: env.get('EXAMPLE_K8S_IMAGE_' + key.upper().replace('-', '_')) or image
            for key, image in images.items()}


def values(images=None, env=None):
    """Assemble public values only; Kubernetes resources belong to the chart."""
    env = os.environ if env is None else env
    return {'images': {**image_sources(env), **(images or {})}, 'platform': {
        'analysisWorkers': analysis_workers_enabled(env), 'configs': {},
        'workerEnvironment': {'norm': {'MAX_INFLIGHT_MESSAGES': str(env.get('NORM_MAX_INFLIGHT_MESSAGES') or 64)}},
        'ui': {'apiBaseUrl': env.get('NEXT_PUBLIC_CFN_UI_API_BASE_URL') or 'http://127.0.0.1:' + str(env.get('MGMT_PORT') or 9000),
               'authUrl': env.get('NEXTAUTH_URL') or 'http://127.0.0.1:' + str(env.get('CF_UI_PORT') or 9001)}}}


def initialize(cluster, objects):
    """Wait for the exact bounded Jobs installed by this render, including failures."""
    cluster.wait("rabbitmq")
    for job in (o for o in objects if o["kind"] == "Job"):
        if job["spec"].get("suspend"):
            continue
        name = job["metadata"]["name"]
        deadline = time.monotonic() + job["spec"]["activeDeadlineSeconds"]
        while True:
            live = json.loads(
                cluster.kubectl(
                    "-n", NAMESPACE, "get", "job", name, "-o", "json", "--request-timeout=10s"
                )
            )
            conditions = live.get("status", {}).get("conditions", [])
            if any(c["type"] == "Complete" and c["status"] == "True" for c in conditions):
                break
            if any(c["type"] == "Failed" and c["status"] == "True" for c in conditions):
                raise RuntimeError("Platform initialization job failed: " + name)
            if time.monotonic() >= deadline:
                raise RuntimeError("Platform initialization job timed out: " + name)
            time.sleep(2)
    cluster.wait("ioc-scale-cf-mgmt-plane-ui")
