# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import unittest

from qualification.infra.config import Config
from qualification.infra.operations import dependency_steps


class CEStopScopeTest(unittest.TestCase):
    def test_stop_selects_the_same_ce_service_as_start(self):
        for mode in ('managed', 'custom'):
            for service in (None, 'policy-engine'):
                with self.subTest(mode=mode, service=service):
                    options = {'mode': mode, 'compose_files': ['shared-compose.yaml']}
                    if service:
                        options['service'] = service
                    config = Config(Path('/installation/setup.yaml'), {
                        'name': 'travel', 'infra': 'docker-compose', 'ce': options,
                        'proxy': {'project': 'shared-project'},
                    })
                    start = dependency_steps(config, 'ce')[-1]['argv']
                    stop = dependency_steps(config, 'ce', stop=True)[-1]['argv']
                    selected = service or 'travel-ce'
                    self.assertEqual(start[-2:], ['--wait', selected])
                    self.assertEqual(stop, start[:start.index('up')] + ['stop', selected])

    def test_platform_stop_still_selects_the_complete_platform(self):
        config = Config(Path('/installation/setup.yaml'), {
            'name': 'travel', 'infra': 'docker-compose',
            'platform': {'mode': 'managed', 'compose_files': ['platform.yaml']},
        })
        stop = dependency_steps(config, 'platform', stop=True)[-1]['argv']
        self.assertEqual(stop[-1], 'stop')


if __name__ == '__main__':
    unittest.main()
