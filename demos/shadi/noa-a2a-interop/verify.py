#!/usr/bin/env python3
"""Assert the native Python-to-Go SLIMRPC probe contract."""

import json
from pathlib import Path


RESULT = Path(__file__).with_name("result.json")


def test_wire_contract(result: dict) -> None:
    assert result["unary"]["text"] == "schedule:09:00"
    assert result["stream"]["text"] == "schedule:09:00"
    assert result["failed"]["state"] == "failed"
    assert result["captured"]["traceparent"] == result["sent"]["traceparent"]
    assert result["captured"]["observe_traceparent"] == result["sent"]["observe_traceparent"]
    assert result["captured"]["json_base64"] == result["expected_go_json_base64"]


def main() -> None:
    test_wire_contract(json.loads(RESULT.read_text()))


if __name__ == "__main__":
    main()
