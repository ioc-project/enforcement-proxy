import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


class HostedBindingTests(unittest.TestCase):
    def test_unicode_payload_is_exact_utf8(self):
        import hosted_activity
        self.assertEqual(hosted_activity.canonical_bytes({"message": "ação"}),
                         '{"message":"ação"}'.encode())

    def test_byte_bound_rejects_multibyte_content(self):
        import hosted_activity
        with self.assertRaises(ValueError):
            hosted_activity.canonical_bytes({"message": "€" * 22000})

    def test_boundary_is_inclusive(self):
        import hosted_activity
        self.assertEqual(len(hosted_activity.canonical_bytes({"message": "a" * 65522})), 65536)
        with self.assertRaises(ValueError):
            hosted_activity.canonical_bytes({"message": "a" * 65523})
