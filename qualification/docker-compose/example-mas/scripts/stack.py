# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Owned CF/SCOPE startup and explicit example MAS onboarding, outside the runtime controller."""
import importlib.util
import json
import os
from pathlib import Path
import sys

DEMO = Path(__file__).resolve().parents[1]
PROJECT = "ioc-scale-demo-example-mas"
_SPEC = importlib.util.spec_from_file_location("example_provision", DEMO / "bootstrap/provision.py")
provisioning = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(provisioning)
bootstrap = provisioning.bootstrap
sys.path.insert(0, str(DEMO.parents[2] / 'scripts/qualification'))
import docker_cli

PLATFORM_STAGES = [
    {'action': 'up', 'services': ['ioc-scale-db'], 'wait': True},
    {'action': 'run', 'services': ['demo-audit-init'], 'container_name': 'ioc-example-mas-audit-init'},
    {'action': 'up', 'services': ['ioc-scale-cfn-svc', 'ioc-analytics-api', 'event-exporter', 'otel-collector', 'rabbitmq'], 'wait': True},
    {'action': 'run', 'services': ['scope-clickhouse-init'], 'container_name': 'ioc-example-mas-clickhouse-bootstrap'},
    {'action': 'run', 'services': ['demo-telemetry-init'], 'container_name': 'ioc-example-mas-telemetry-init'},
    {'action': 'up', 'services': ['ioc-scale-cf-mgmt-plane-ui', 'norm']},
    {'action': 'up', 'services': ['scope-rabbitmq-init']},
    {'action': 'up', 'services': ['ioc-scale-cf-mgmt-plane-ui'], 'wait': True},
]


class ExamplePlatform:
    def __init__(self, values, env, command, compose_callback, owner=None):
        self.values, self.env, self.command, self.compose = values, env, command, compose_callback
        self.root = Path(values.get("DEMO_ROOT", DEMO))
        self.automatic = self.root / ".local/automatic"
        self.config = bootstrap.load_config(self.root / "config/bootstrap.json")
        self.management = bootstrap.Management(values.get("DEMO_MGMT_URL", "http://127.0.0.1:9000"))
        self.timeout = float(values.get("DEMO_WAIT_TIMEOUT", "180"))
        self.ids = None
        self.owner = Path(owner or self.root / '.env')

    def cli(self, action, **options):
        files = self.values['COMPOSE_FILE'].split(os.pathsep)[:2]
        return docker_cli.management(self.owner, action, bootstrap=self.config, compose_files=files,
            environment=self.env, management_url=self.management.base,
            cfn_name=self.values.get('CFN_NAME') or self.env.get('CFN_NAME', ''),
            platform_files=[*files, self.root / 'compose/compose.init.yaml'], platform_stages=PLATFORM_STAGES, **options)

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
        self.cli('platform-up')
        self.cli('bind-workspace')

    def provision(self):
        legacy = self.automatic / 'provisioning-receipt.json'
        identity = self.automatic / 'identities.json'
        if legacy.exists():
            input_hash = provisioning.digest(provisioning.json_bytes({'config': self.config,
                'cfn_name': self.values.get('CFN_NAME', '')}))
            record = provisioning.load_receipt(legacy, self.config, self.management.base, input_hash)
            if record['state'] != 'complete':
                raise ValueError('Legacy Example MAS registration is incomplete. Recover its exact operation with '
                                 'bootstrap/provision.py before CLI adoption; retain the receipt and canonical artifacts.')
            if not identity.is_file() or json.loads(identity.read_text()) != provisioning.identity_document(record) or any(
                not (self.automatic / name).is_file() or record.get('artifact_hashes', {}).get(name)
                != provisioning.digest((self.automatic / name).read_bytes()) for name in provisioning.ARTIFACTS):
                raise ValueError('Legacy Example MAS canonical artifacts changed; recover the recorded identity')
            return identity
        manifest = {'name': self.config['mas_name'], 'description': self.config['mas_description'],
            'agents': [{'key': role, 'name': name, 'workload_ref': f'compose:{PROJECT}/service:{role}'}
                       for role, name in provisioning.AGENTS],
            'mcp_servers': [{'key': 'mcp', 'name': 'Example MCP', 'workload_ref': f'compose:{PROJECT}/service:mcp',
                             'transport': 'streamable-http', 'config': {'url': 'http://mcp:8000/mcp'}}], 'providers': []}
        self.cli('register', manifest=manifest,
                 recover_id=self.values.get('DEMO_RECOVER_MAS_ID') or self.env.get('DEMO_RECOVER_MAS_ID') or None)
        return identity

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
        cli_receipt = self.root / '.local/ioc-proxy-cli/management/registration.json'
        if automatic and not (self.automatic / 'provisioning-receipt.json').exists() and cli_receipt.is_file():
            record = json.loads(cli_receipt.read_text())
            expected = self.automatic / 'identities.json'
            if record.get('state') != 'complete' or record.get('identity') != ids or not expected.is_file() or json.loads(expected.read_text()) != ids:
                raise ValueError('Automatic identity differs from its completed CLI registration receipt')
            directory = self.automatic
        elif automatic:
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
            if name == "mas-id" and automatic and target.exists() and target.read_bytes() != raw:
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
        self.cli('platform-up')
        self.cli('ce-up')

    def associate(self):
        if self.ids is None:
            raise ValueError("Prepare canonical CE inputs before associating the CE")
        return self.cli('associate-ce')
