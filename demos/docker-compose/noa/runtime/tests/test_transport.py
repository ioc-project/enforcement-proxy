# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Application transport aliases come from the controller's generated bindings."""
import os
import unittest
from unittest.mock import patch

from noa_demo.transport import peer


class TransportTest(unittest.TestCase):
    def test_generated_binding_selects_the_actual_trusted_peer(self):
        with patch.dict(os.environ, {"SHADI_PEERS": '{"schedule_agent":"selected-schedule-slot"}'}):
            self.assertEqual(peer("schedule_agent"), "selected-schedule-slot")

    def test_missing_or_malformed_binding_fails_without_a_default_alias(self):
        for raw in ("", "not-json", "null", "[]", '{}', '{"schedule_agent":null}',
                    '{"schedule_agent":""}', '{"schedule_agent":"../peer"}'):
            with self.subTest(raw=raw), patch.dict(os.environ, {"SHADI_PEERS": raw}):
                with self.assertRaisesRegex(RuntimeError, "SHADi peer binding unavailable"):
                    peer("schedule_agent")
