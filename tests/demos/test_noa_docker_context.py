# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Canonical Envoy replicas remain selectable without container-name guesses."""
import importlib.util
import json
import os
from pathlib import Path
import sys
import unittest
from unittest import mock

DIRECTORY = Path(__file__).resolve().parents[2] / "qualification/docker-compose/noa/verification"
sys.path.insert(0, str(DIRECTORY))
SPEC = importlib.util.spec_from_file_location("noa_docker_context", DIRECTORY / "docker_context.py")
context = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(context)


class DockerContextTests(unittest.TestCase):
    def setUp(self):
        self.environment = mock.patch.dict(os.environ, {"COMPOSE_PROJECT_NAME": "owned", "NOA_ADAPTER": "envoy"})
        self.environment.start()
        self.addCleanup(self.environment.stop)

    def choose(self, candidates):
        identity = mock.Mock(mas_id="canonical-mas")
        identity.route.return_value = ("canonical-agent", "canonical-agent")

        def output(command, **kwargs):
            if command[1] == "ps":
                self.assertIn("label=com.docker.compose.project=owned", command)
                self.assertIn("label=com.docker.compose.oneoff=False", command)
                return "" if any("label=com.docker.compose.service=" in value for value in command) else "\n".join(candidates)
            self.assertEqual(command[1], "inspect")
            return json.dumps(candidates[command[-1]])

        with mock.patch.object(context.subprocess, "check_output", side_effect=output), mock.patch.object(context, "load_deployment_identity", return_value=identity):
            return context.container_for_service("noa-moderator")

    def test_selects_exact_canonical_identity_in_project(self):
        self.assertEqual(self.choose({"physical": ["MAS_ID=canonical-mas", "WORKSPACE=default", "AGENT_ID=canonical-agent"]}), "physical")

    def test_rejects_other_mas_workspace_or_ambiguous_replica(self):
        good = ["MAS_ID=canonical-mas", "WORKSPACE=default", "AGENT_ID=canonical-agent"]
        for candidates in ({"wrong-mas": ["MAS_ID=other", "WORKSPACE=default", "AGENT_ID=canonical-agent"]}, {"wrong-workspace": ["MAS_ID=canonical-mas", "WORKSPACE=other", "AGENT_ID=canonical-agent"]}, {"one": good, "two": good}):
            with self.subTest(candidates=candidates), self.assertRaises(ValueError):
                self.choose(candidates)

    def test_native_dependency_still_uses_exact_compose_service(self):
        with mock.patch.object(context.subprocess, "check_output", return_value="native-id\n"):
            self.assertEqual(context.container_for_service("clickhouse-server"), "native-id")


if __name__ == "__main__":
    unittest.main()
