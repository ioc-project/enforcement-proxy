import unittest

from allow_qualification import validate_execution
from enforcement import arm_block_cases


class ShadiExecutionEvidenceTest(unittest.TestCase):
    def test_block_cases_inherit_deterministically_armed_trace(self):
        cases = [{"identity": "noa-caller"}, {"identity": "noa-moderator"}]
        references = iter(("00-" + "1" * 32 + "-" + "2" * 16 + "-01",
                           "00-" + "3" * 32 + "-" + "4" * 16 + "-01"))

        armed = arm_block_cases(cases, lambda: next(references))

        self.assertEqual([case["parent"] for case in armed], [
            "00-" + "1" * 32 + "-" + "2" * 16 + "-01",
            "00-" + "3" * 32 + "-" + "4" * 16 + "-01",
        ])
        self.assertNotIn("parent", cases[0])

    def test_accepts_only_real_shadi_runtime_destinations(self):
        before = {
            "moderator": 2,
            "schedule-agent": 3,
            "itinerary-agent": 4,
            "concierge-agent": 5,
        }
        after = {name: count + 1 for name, count in before.items()}

        self.assertEqual(validate_execution(before, after), {
            name: 1 for name in before
        })
