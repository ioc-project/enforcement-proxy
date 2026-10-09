import unittest
from unittest.mock import patch

from scripts.docs import publish_docs_to_confluence as publish


class ConfluenceClientTests(unittest.TestCase):
    def test_v2_page_lookup_falls_back_to_legacy_title_search(self):
        target = publish.parse_space_url("https://cisco-eti.atlassian.net/wiki/spaces/IST")
        client = publish.ConfluenceClient(target, "token")
        existing = {
            "id": "123",
            "title": "Spec — SLIM mediation",
            "version": {"number": 4},
            "body": {"storage": {"value": "<p>old</p>"}},
            "ancestors": [{"id": "22"}],
        }

        with patch.object(client, "get_json", return_value={"results": []}), patch.object(
            client, "legacy_get_json", return_value={"results": [existing]}
        ):
            got = client.find_page_v2("456", existing["title"])

        self.assertEqual(got, existing)


if __name__ == "__main__":
    unittest.main()
