"""Operator CRD ownership during NOA Helm release upgrades."""
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import Mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'demos/mini-kube/noa/runtime'))
import helm_deploy

class OperatorCRDOwnershipTest(unittest.TestCase):
    def test_fresh_cluster_creates_the_optional_binding_crd(self):
        self.assertTrue(helm_deploy.operator_crd_create(Mock(kubectl=Mock(return_value=''))))

    def test_existing_unowned_or_foreign_crd_is_not_claimed(self):
        for annotations in ({}, {'meta.helm.sh/release-name': 'other',
                                 'meta.helm.sh/release-namespace': helm_deploy.OPERATOR_NAMESPACE}):
            cluster = Mock(kubectl=Mock(return_value=json.dumps({'metadata': {'annotations': annotations}})))
            self.assertFalse(helm_deploy.operator_crd_create(cluster))

    def test_this_operator_release_retains_its_crd_on_upgrade(self):
        cluster = Mock(kubectl=Mock(return_value=json.dumps({'metadata': {'annotations': {
            'meta.helm.sh/release-name': 'noa',
            'meta.helm.sh/release-namespace': helm_deploy.OPERATOR_NAMESPACE}}})))
        self.assertTrue(helm_deploy.operator_crd_create(cluster))
