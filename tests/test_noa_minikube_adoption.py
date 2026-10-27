"""Cleanup ordering and identity guards for local adapter transitions."""
import importlib.util
import json
from pathlib import Path
import unittest
from unittest.mock import Mock

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('noa_adoption', ROOT / 'demos/mini-kube/noa/runtime/adoption.py')
adoption = importlib.util.module_from_spec(spec)
spec.loader.exec_module(adoption)


class AdoptionTest(unittest.TestCase):
    def test_cleanup_uses_observed_hash_and_removes_mas_before_binding(self):
        b = {'metadata': {'name': 'binding'}, 'spec': {'profileName': 'noa-profile', 'workloadName': 'noa-schedule-agent',
             'configurationHash': 'observed-hash', 'masName': 'mas', 'masUID': 'uid'},
             'status': {'conditions': [{'type': 'DeAdopted', 'status': 'True'}]}}
        c = Mock()
        c.kubectl.side_effect = lambda *args: json.dumps({'items': [b]}) if 'mediationbindings' in args else 'exists'
        adoption.deactivate(c)
        calls = [call.args for call in c.kubectl.call_args_list]
        self.assertTrue(any('ioc.cisco.com/de-adopt=observed-hash' in args for args in calls))
        deletes = [args for args in calls if 'delete' in args]
        self.assertIn('multiagentsystem', deletes[0])
        self.assertIn('mediationbinding', deletes[1])
        self.assertFalse(any('finalizers' in str(args) or '--force' in args for args in calls))

    def test_retained_cr_uid_does_not_need_rebinding(self):
        b = {'metadata': {'name': 'binding'}, 'spec': {'profileName': 'noa-profile', 'workloadName': 'noa-schedule-agent', 'masName': 'mas', 'masUID': 'uid'}}
        c = Mock()
        c.kubectl.side_effect = lambda *args: json.dumps({'items': [b]}) if 'mediationbindings' in args else json.dumps({'metadata': {'uid': 'uid'}})
        self.assertFalse(adoption.needs_rebind(c, 'mas'))
        self.assertTrue(adoption.needs_rebind(c, 'other-mas'))
