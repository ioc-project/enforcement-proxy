# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The retained SHADi fixture cannot extend the original authorization budget."""
import os
import unittest
from unittest.mock import patch
from noa_demo.shadi_evidence import DecisionBudget


class ShadiBudgetTest(unittest.TestCase):
    def test_duration_units_and_monotonic_clock_prevent_budget_extension(self):
        for value, seconds in (("100ms", 0.1), ("1.5s", 1.5), ("1m2s", 62)):
            with patch.dict(os.environ, {"NOA_DECISION_TIMEOUT": value}), \
                    patch("noa_demo.shadi_evidence.time.time", return_value=1000), \
                    patch("noa_demo.shadi_evidence.time.monotonic", return_value=10):
                budget = DecisionBudget.start()
                self.assertEqual(budget.deadline_ms, int((1000+seconds)*1000))
            with patch("noa_demo.shadi_evidence.time.time", return_value=999), \
                    patch("noa_demo.shadi_evidence.time.monotonic", return_value=10+seconds+0.01), \
                    self.assertRaises(TimeoutError):
                budget.remaining()
        for value in ("0s", "-1s", "nan", "2", "inf", "1sBAD"):
            with patch.dict(os.environ, {"NOA_DECISION_TIMEOUT": value}), self.assertRaises(ValueError):
                DecisionBudget.start()
