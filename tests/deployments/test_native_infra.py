# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import base64
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import Mock, patch

from qualification import native_infra as infra


class NativeInfrastructureTest(unittest.TestCase):
    def test_calico_template_preserves_unrendered_mtu_and_other_settings(self):
        template = '{"cniVersion":"0.3.1","plugins":[{"type":"calico","mtu":__CNI_MTU__},{"type":"portmap"}]}'
        updated = infra.calico_config(template)
        self.assertIn('"mtu": __CNI_MTU__', updated)
        self.assertEqual(infra.calico_config(updated), updated)
        rendered = json.loads(infra.calico_config(template.replace('__CNI_MTU__', '1440')))
        self.assertEqual(rendered['cniVersion'], '1.0.0')
        self.assertEqual(rendered['plugins'][0]['mtu'], 1440)
        for wrong in ['other', 'istio-cni']:
            with self.assertRaises(ValueError):
                infra.calico_config(template.replace('portmap', wrong))

    def test_signing_seed_is_create_only_and_never_an_argument(self):
        cluster = Mock()
        seed, public = os.urandom(32), os.urandom(32)
        results = [bytes.fromhex('302e020100300506032b657004220420') + seed,
                   bytes.fromhex('302a300506032b6570032100') + public]
        with patch.object(subprocess, 'check_output', side_effect=results):
            result = infra.signing_key(cluster, 'demo-system')
        self.assertEqual(base64.b64decode(result), public)
        preview, create = cluster.kubectl.call_args_list
        self.assertIn('--dry-run=server', preview.args)
        self.assertEqual(preview.args[:-1], create.args)
        self.assertEqual(create.args[:5], ('-n', 'demo-system', 'create', 'secret', 'generic'))
        self.assertNotIn(base64.b64encode(seed).decode(), str(create.args))
        self.assertEqual(base64.b64decode(create.kwargs['stdin']), seed)

    def test_probe_uses_the_selected_context_and_previews_before_apply(self):
        cluster = infra.Cluster('test-profile')
        with patch.object(infra, 'run') as run:
            cluster.apply([{'kind': 'Namespace'}])
        preview, apply = run.call_args_list
        for call in (preview, apply):
            self.assertEqual(call.args[:3], ('kubectl', '--context', 'test-profile'))
        self.assertIn('--dry-run=client', preview.args)
        self.assertEqual(preview.kwargs, apply.kwargs)

    def test_gateway_failure_stops_temporary_services_and_exports_no_settings(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(infra, 'run'), \
                patch.object(infra.gateway, 'Installation') as installation, \
                patch.dict(os.environ, IOC_CF_ENFORCEMENT_ADDRESS='cf:9003'):
            state = Path(tmp)
            instance = installation.return_value
            instance.start_gateway.side_effect = RuntimeError('registration')
            with self.assertRaisesRegex(RuntimeError, 'registration'):
                infra.bootstrap_gateway(state, 'test-net', 'operator', 'middleware')
            instance.compose.assert_called_once_with('down')
            self.assertEqual(instance.run.call_args.args[-1], 'down')
            self.assertFalse((state / 'gateway.env').exists())
