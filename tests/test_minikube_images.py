"""Normalize Docker Hub aliases when checking Minikube's imported tag inventory."""
import unittest

from scripts.deploy.minikube_images import canonical


class MinikubeImageNamesTest(unittest.TestCase):
    def test_docker_hub_aliases_match_runtime_names(self):
        for name in ("core:dev", "docker.io/core:dev", "docker.io/library/core:dev",
                     "index.docker.io/core:dev", "index.docker.io/library/core:dev"):
            with self.subTest(name=name):
                self.assertEqual(canonical(name), "library/core:dev")
        self.assertEqual(canonical("team/core:dev"), canonical("docker.io/team/core:dev"))

    def test_private_registries_and_ports_remain_distinct(self):
        for name in ("ghcr.io/team/core:dev", "localhost:5000/core:dev", "registry:5000/team/core:dev"):
            with self.subTest(name=name):
                self.assertEqual(canonical(name), name)
