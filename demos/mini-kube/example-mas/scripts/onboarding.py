# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit create-once CFN onboarding; the runtime operator only consumes IDs."""
import importlib.util
from pathlib import Path
from urllib.parse import quote
import identity

DEMO = Path(__file__).resolve().parents[1]
_spec = importlib.util.spec_from_file_location(
    "example_k8s_provision", DEMO / "bootstrap/provision.py"
)
provisioner = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(provisioner)
bootstrap = provisioner.bootstrap


def config():
    return bootstrap.load_config(DEMO / "config/bootstrap.json")


def bind(cluster, env):
    with cluster.forward("ioc-scale-cf-mgmt-svc", 9000, namespace=identity.NAMESPACE) as base:
        workspace, changed = provisioner.retry(
            lambda: bootstrap.bind_workspace(
                bootstrap.Management(base), config(), env.get("CFN_NAME") or "example-mas-minikube"
            ),
            120,
        )
    if changed:
        cluster.kubectl(
            "-n", identity.NAMESPACE, "rollout", "restart", "deployment/ioc-scale-cfn-svc"
        )
        cluster.wait("ioc-scale-cfn-svc", namespace=identity.NAMESPACE)
    return workspace


def provision(cluster, env, output):
    """Persist requested UUID agent IDs and CFN-returned MAS/MCP IDs with a receipt."""
    bind(cluster, env)
    profile = env.get("EXAMPLE_K8S_PROFILE") or "ioc-example-mas"
    origin = (
        f"kubernetes:{profile}/namespace:{identity.NAMESPACE}/service:ioc-scale-cf-mgmt-svc:9000"
    )
    with cluster.forward("ioc-scale-cf-mgmt-svc", 9000, namespace=identity.NAMESPACE) as base:
        return provisioner.provision(
            bootstrap.Management(base),
            config(),
            output,
            cfn_name=env.get("CFN_NAME") or "example-mas-minikube",
            recover_mas_id=env.get("DEMO_RECOVER_MAS_ID") or None,
            management_origin=origin,
        )


def associate(cluster, ids, env):
    """Read only the exact supplied MAS and verify typed membership before association."""
    identity.validate(ids)
    workspace = bind(cluster, env)
    with cluster.forward("ioc-scale-cf-mgmt-svc", 9000, namespace=identity.NAMESPACE) as base:
        management = bootstrap.Management(base)
        path = (
            "/api/workspaces/"
            + quote(workspace, safe="")
            + "/multi-agentic-systems/"
            + quote(ids["mas_id"], safe="")
        )
        detail = provisioner.retry(lambda: management.call(path), 120)
        if not isinstance(detail, dict) or detail.get("id") != ids["mas_id"]:
            raise ValueError("Supplied canonical MAS ID is absent from the selected workspace")
        agents, servers = detail.get("agents"), detail.get("mcp_servers")
        if (
            not isinstance(agents, list)
            or len(agents) != 2
            or not isinstance(servers, list)
            or len(servers) != 1
            or any(not isinstance(record, dict) for record in agents + servers)
            or {a.get("agent_id") for a in agents}
            != {w["agent_id"] for w in ids["workloads"] if w["kind"] == "agent"}
            or {s.get("id") for s in servers}
            != {w["mcp_server_id"] for w in ids["workloads"] if w["kind"] == "mcp_server"}
        ):
            raise ValueError(
                "Supplied workload IDs differ from exact registered MAS resource kinds"
            )
        provisioner.retry(
            lambda: bootstrap.associate_ce(management, workspace, ids["mas_id"], config()), 120
        )
