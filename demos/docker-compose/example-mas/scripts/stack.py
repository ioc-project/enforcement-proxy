# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Owned CF/OXP startup and explicit example MAS onboarding, outside the runtime controller."""
import importlib.util
import json
from pathlib import Path
from urllib.parse import quote

DEMO = Path(__file__).resolve().parents[1]
PROJECT = "ioc-scale-demo-example-mas"
_SPEC = importlib.util.spec_from_file_location("example_provision", DEMO / "bootstrap/provision.py")
provisioning = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(provisioning)
bootstrap = provisioning.bootstrap


class ExamplePlatform:
    def __init__(self, values, env, command, compose_callback):
        self.values, self.env, self.command, self.compose = values, env, command, compose_callback
        self.root = Path(values.get("DEMO_ROOT", DEMO))
        self.automatic = self.root / ".local/automatic"
        self.config = bootstrap.load_config(self.root / "config/bootstrap.json")
        self.management = bootstrap.Management(values.get("DEMO_MGMT_URL", "http://127.0.0.1:9000"))
        self.timeout = float(values.get("DEMO_WAIT_TIMEOUT", "180"))
        self.ids = None

    def preflight(self):
        """Reject foreign containers before any stack mutation, including stopped ones."""
        document = json.loads(self.compose("config", "--format", "json"))
        expected = {
            s["container_name"]
            for s in document.get("services", {}).values()
            if s.get("container_name")
        }
        existing = set(
            self.command("docker", "ps", "-a", "--format", "{{.Names}}", env=self.env).splitlines()
        )
        selected = sorted(expected & existing)
        if selected:
            for container in json.loads(self.command("docker", "inspect", *selected, env=self.env)):
                labels = container.get("Config", {}).get("Labels") or {}
                if labels.get("com.docker.compose.project") != PROJECT:
                    raise ValueError(
                        "Managed example-mas platform conflicts with foreign container "
                        + container["Name"].lstrip("/")
                        + ". Stop its owning stack before starting this mutually exclusive CF stack; existing volumes are preserved."
                    )

    def up(self):
        self.preflight()
        self.compose("up", "-d", "--wait", "--wait-timeout", str(int(self.timeout)), "ioc-scale-db")
        self.compose(
            "exec",
            "-T",
            "ioc-scale-db",
            "sh",
            "-ec",
            """if ! psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT 1 FROM pg_database WHERE datname = 'cfn_audit'" | grep -q 1; then psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "CREATE DATABASE cfn_audit"; fi""",
        )
        self.compose(
            "up",
            "-d",
            "--no-build",
            "--wait",
            "--wait-timeout",
            str(int(self.timeout)),
            "ioc-scale-cfn-svc",
            "oxp-api",
            "otel-collector",
        )
        self.compose("run", "--rm", "-T", "oxp-clickhouse-init")
        sql = (self.root / "config/telemetry/otel-logs-compat.sql").read_text()
        self.compose(
            "exec",
            "-T",
            "clickhouse-server",
            "sh",
            "-ec",
            'clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --multiquery --query "$1"',
            "sh",
            sql,
        )
        self.compose(
            "up",
            "-d",
            "--no-build",
            "ioc-scale-cf-mgmt-plane-ui",
            "norm",
            "embedding",
            "mce",
            "grouping",
            "hierarchical-grouping",
            "analysis",
            "decision-block",
            "stateful-eval",
        )
        self.compose("up", "-d", "--no-build", "oxp-rabbitmq-init")
        self.compose(
            "up",
            "-d",
            "--no-build",
            "--wait",
            "--wait-timeout",
            str(int(self.timeout)),
            "ioc-scale-cf-mgmt-plane-ui",
        )
        _, changed = provisioning.retry(
            lambda: bootstrap.bind_workspace(
                self.management, self.config, self.values.get("CFN_NAME", "")
            ),
            self.timeout,
        )
        if changed:
            self.compose("restart", "ioc-scale-cfn-svc")
            self.compose(
                "up",
                "-d",
                "--wait",
                "--no-deps",
                "--wait-timeout",
                str(int(self.timeout)),
                "ioc-scale-cfn-svc",
            )

    def provision(self):
        return provisioning.provision(
            self.management,
            self.config,
            self.automatic,
            timeout=self.timeout,
            cfn_name=self.values.get("CFN_NAME", ""),
            recover_mas_id=self.values.get("DEMO_RECOVER_MAS_ID")
            or self.env.get("DEMO_RECOVER_MAS_ID")
            or None,
        )

    def prepare_ce(self, ids):
        """Render exact identity fields; external IDs never consume an owned receipt."""
        if isinstance(ids, (str, Path)):
            ids = json.loads(Path(ids).read_text())
        if (
            not isinstance(ids, dict)
            or ids.get("workspace") != "default"
            or not provisioning.valid_id(ids.get("mas_id"))
        ):
            raise ValueError(
                "CE preparation requires a canonical default-workspace identity document"
            )
        mapping = {}
        for workload in ids.get("workloads", []):
            role = next(
                (
                    r
                    for r in ("coordinator", "worker", "mcp")
                    if workload.get("workload_ref") == f"compose:{PROJECT}/service:{r}"
                ),
                None,
            )
            kind = "mcp_server" if role == "mcp" else "agent"
            key = "mcp_server_id" if kind == "mcp_server" else "agent_id"
            if (
                role is None
                or role in mapping
                or workload.get("kind") != kind
                or not provisioning.valid_id(workload.get(key))
            ):
                raise ValueError(
                    "CE preparation requires exact coordinator, worker and MCP workload identities"
                )
            mapping[role] = workload[key]
        if (
            set(mapping) != {"coordinator", "worker", "mcp"}
            or mapping["coordinator"] == mapping["worker"]
        ):
            raise ValueError(
                "CE preparation requires two distinct agents and one real MCP identity"
            )
        selected = self.values.get("RUNTIME_IDENTITY_FILE", "")
        automatic = (
            Path(selected).resolve() == (self.automatic / "identities.json").resolve()
            if selected
            else False
        )
        if automatic:
            receipt = self.automatic / "provisioning-receipt.json"
            expected = self.automatic / "identities.json"
            if (
                not receipt.is_file()
                or not expected.is_file()
                or json.loads(expected.read_text()) != ids
            ):
                raise ValueError(
                    "Automatic CE inputs require their unchanged canonical ownership artifacts"
                )
            input_hash = provisioning.digest(
                provisioning.json_bytes(
                    {"config": self.config, "cfn_name": self.values.get("CFN_NAME", "")}
                )
            )
            record = provisioning.load_receipt(
                receipt, self.config, self.management.base, input_hash
            )
            if (
                record.get("state") != "complete"
                or provisioning.identity_document(record) != ids
                or any(
                    (self.automatic / name).is_symlink()
                    or not (self.automatic / name).is_file()
                    or record.get("artifact_hashes", {}).get(name)
                    != provisioning.digest((self.automatic / name).read_bytes())
                    for name in provisioning.ARTIFACTS
                )
            ):
                raise ValueError("Automatic identity differs from its completed ownership receipt")
            directory = self.automatic
        else:
            # Hash the complete identity and management origin so supplied IDs do
            # not overwrite automatic provisioning or another external context.
            context = provisioning.json_bytes({"identity": ids, "management": self.management.base})
            directory = self.root / ".local/external" / provisioning.digest(context)
        directory.mkdir(parents=True, exist_ok=True)
        template = json.loads((self.root / "config/config.json").read_text())

        def render(value):
            if isinstance(value, dict):
                return {
                    key: (
                        [mapping[role] for role in field]
                        if key in ("sources", "destinations")
                        else render(field)
                    )
                    for key, field in value.items()
                }
            if isinstance(value, list):
                return [render(item) for item in value]
            return value

        policy = provisioning.json_bytes(render(template))
        mas = (ids["mas_id"] + "\n").encode()
        # JSON is also YAML: preserve arbitrary canonical IDs as quoted data.
        expression = "source.service_name == " + json.dumps(ids["mas_id"])
        events = provisioning.json_bytes(
            {
                "rules": [
                    {"rule": expression, "callback_url": "http://ioc-scale-cf-demo-ce:18000/events"}
                ]
            }
        )
        artifacts = {"ce-config.json": policy, "mas-id": mas, "event-rules.yaml": events}
        for name, raw in artifacts.items():
            target = directory / name
            if name == "mas-id" and automatic and target.read_bytes() != raw:
                raise ValueError("Automatic MAS ID changed from its canonical ownership artifact")
            if not target.is_file() or target.read_bytes() != raw:
                provisioning.atomic_write(target, raw)
        self.values.update(
            DEMO_CE_CONFIG_FILE=str(directory / "ce-config.json"),
            DEMO_IDENTITY_DIRECTORY=str(directory),
            DEMO_CE_INPUT_DIGEST=provisioning.digest(policy + mas + events),
            EXAMPLE_EVENT_SERVICE=ids["mas_id"],
            EXAMPLE_EVENT_RULES_FILE=str(directory / "event-rules.yaml"),
        )
        self.ids = ids
        return directory

    def start_ce(self):
        if self.ids is None:
            raise ValueError("Prepare canonical CE inputs before starting the CE")
        self.env.update(self.values)
        # The event exporter reads rules once at startup. A changed mount path
        # recreates it before CE events can be used for a disposition.
        self.compose("up", "-d", "--no-build", "event-exporter", "otel-collector")
        self.compose(
            "up",
            "-d",
            "--no-build",
            "--wait",
            "--wait-timeout",
            str(int(self.timeout)),
            "ioc-scale-cf-demo-ce",
        )

    def associate(self):
        if self.ids is None:
            raise ValueError("Prepare canonical CE inputs before associating the CE")
        workspaces = self.management.call("/api/workspaces").get("workspaces", [])
        default = [w for w in workspaces if w.get("name") == "Default Workspace"]
        if len(default) != 1 or not default[0].get("cfn_id"):
            raise ValueError("Exactly one bound default workspace is required for CE association")
        workspace = default[0]["id"]
        # Adoption only verifies the exact supplied MAS; it never creates or
        # resolves a resource by its display name.
        detail = self.management.call(
            "/api/workspaces/"
            + quote(workspace, safe="")
            + "/multi-agentic-systems/"
            + quote(self.ids["mas_id"], safe="")
        )
        if not isinstance(detail, dict) or detail.get("id") != self.ids["mas_id"]:
            raise ValueError("Supplied canonical MAS ID does not exist in the selected workspace")
        agents = detail.get("agents", [])
        servers = detail.get("mcp_servers", [])
        observed_agents = {a.get("agent_id") for a in agents if isinstance(a, dict)}
        observed_servers = {s.get("id") for s in servers if isinstance(s, dict)}
        requested_agents = {w["agent_id"] for w in self.ids["workloads"] if w["kind"] == "agent"}
        requested_servers = {
            w["mcp_server_id"] for w in self.ids["workloads"] if w["kind"] == "mcp_server"
        }
        if (
            observed_agents != requested_agents
            or observed_servers != requested_servers
            or len(agents) != 2
            or len(servers) != 1
        ):
            raise ValueError(
                "Supplied workload IDs do not match the exact registered MAS resources"
            )
        provisioning.retry(
            lambda: bootstrap.associate_ce(
                self.management, workspace, self.ids["mas_id"], self.config
            ),
            self.timeout,
        )
