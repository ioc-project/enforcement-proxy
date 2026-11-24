# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Public selectors and initialization waits for the Helm-owned CF/OXP platform."""
import os
import time
import json
from pathlib import Path

DEMO = Path(__file__).resolve().parents[1]
NAMESPACE = "ioc-example-mas-demo"
WORKERS = (
    "norm",
    "embedding",
    "mce",
    "grouping",
    "hierarchical-grouping",
    "analysis",
    "decision-block",
    "stateful-eval",
)
WORKER_OPTIONS = {
    "embedding": {
        "EMBEDDING_OUTPUT_QUEUE": "new_session_to_grouping,new_session_embedding_to_decision_block"
    },
    "mce": {"MCE_INPUT_QUEUE": "new_session_to_mce", "MCE_OUTPUT_QUEUE": "new_session_to_grouping"},
    "grouping": {"GROUPING_INPUT_QUEUE": "new_session_to_grouping"},
    "analysis": {
        "ANALYSIS_INPUT_QUEUE": "new_session_to_analysis",
        "ANOMALY_CONFIG_FILE": "",
        "CONSISTENCY_CONFIG_FILE": "",
        "NORMAL_BEHAVIOUR_CONFIG_FILE": "",
    },
    "decision-block": {
        "DB_INPUT_QUEUE": "new_session_embedding_to_decision_block",
        "DB_NSEVAL_OUTPUT_Q": "new_session_to_nseval",
        "DB_STATEFUL_OUTPUT_Q": "new_session_to_stateful_eval",
    },
    "stateful-eval": {"STATEFUL_EVAL_INPUT_QUEUE": "new_session_to_stateful_eval"},
}


def analysis_workers_enabled(env=None):
    env = os.environ if env is None else env
    setting = env.get("EXAMPLE_K8S_ANALYSIS_WORKERS", "true").lower()
    if setting not in ("true", "false"):
        raise ValueError("EXAMPLE_K8S_ANALYSIS_WORKERS must be true or false")
    return setting == "true"


def image_sources(env=None):
    env = os.environ if env is None else env
    registry = env.get("OXP_REGISTRY") or "ghcr.io/cisco-eti/oxp/container-images"
    tag = env.get("OXP_IMG_TAG") or "latest"
    images = {
        "oxp-" + name: f"{registry}/oxp-worker-{name}:{tag}"
        for name in WORKERS
        if analysis_workers_enabled(env)
    }
    images.update(
        {
            "rabbitmq": "rabbitmq:3-management",
            "mgmt-ui": f"{env.get('CF_REGISTRY') or 'ghcr.io/ioc-project'}/ioc-scale-cf-ui:{env.get('CF_UI_TAG') or 'latest'}",
        }
    )
    return {
        key: env.get("EXAMPLE_K8S_IMAGE_" + key.upper().replace("-", "_")) or image
        for key, image in images.items()
    }


def _mce_config(env):
    selected = env.get("MCE_CONFIG_FILE")
    if not selected:
        return (DEMO / "helm/files/mce_config.yaml").read_text()
    path = Path(selected).expanduser()
    if not path.is_absolute():
        path = DEMO / path
    if not path.is_file():
        raise FileNotFoundError("MCE_CONFIG_FILE does not name a file: " + str(path))
    return path.read_text()


def values(images=None, env=None):
    """Assemble public values only; Kubernetes resources belong to the chart."""
    env = os.environ if env is None else env
    concurrency = dict(zip(WORKERS, (64, 16, 16, 16, 1, 3, 8, 8)))
    workers = {}
    for name in WORKERS:
        worker = {
            key: env.get(key) or default for key, default in WORKER_OPTIONS.get(name, {}).items()
        }
        worker["MAX_INFLIGHT_MESSAGES"] = str(
            env.get(name.upper().replace("-", "_") + "_MAX_INFLIGHT_MESSAGES") or concurrency[name]
        )
        if env.get("MLFLOW_HOST") and env.get("MLFLOW_PORT"):
            worker["MLFLOW_TRACKING_URI"] = f"http://{env['MLFLOW_HOST']}:{env['MLFLOW_PORT']}"
        workers[name] = worker
    return {
        "images": {**image_sources(env), **(images or {})},
        "platform": {
            "analysisWorkers": analysis_workers_enabled(env),
            "configs": {"mce_config.yaml": _mce_config(env)},
            "workerEnvironment": workers,
            "embeddingModel": env.get("EMBEDDING_MODEL") or "azure/text-embedding-3-small",
            "ui": {
                "apiBaseUrl": env.get("NEXT_PUBLIC_CFN_UI_API_BASE_URL")
                or "http://127.0.0.1:" + str(env.get("MGMT_PORT") or 9000),
                "authUrl": env.get("NEXTAUTH_URL")
                or "http://127.0.0.1:" + str(env.get("CF_UI_PORT") or 9001),
            },
        },
    }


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
