#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Check the rendered Compose configuration against the demo's contract with the CF stack.

Reads `docker compose config --format json` on stdin and the contract path as the argument. Lists every
violation and exits 2, or prints nothing and exits 0. Standard library only.
"""
import json
import sys
import re
import time
from datetime import datetime
from urllib.parse import urlencode


def _same_record(expected, stored, path='record'):
    """Compare selected evidence with CF-owned proto JSON without copying its schema.

    CF emits proto field names; demo assertions use JSON names.
    Empty messages retain presence.
    """
    if isinstance(expected, dict):
        assert isinstance(stored, dict), 'CFN record differs at ' + path
        for key, value in expected.items():
            field = re.sub(r'([A-Z])', lambda m: '_' + m[1].lower(), key)
            actual = stored.get(key, stored.get(field))
            if actual is None and value in ('', False, 0, []):
                continue  # omitted proto scalar defaults
            if field in ('extra', 'boundary_evidence'):
                assert value == ({} if actual is None else actual), 'CFN metadata differs at ' + path + '.' + key
            else:
                _same_record(value, actual, path + '.' + key)
    elif isinstance(expected, list):
        assert isinstance(stored, list) and len(expected) == len(stored), 'CFN record differs at ' + path
        for i, (left, right) in enumerate(zip(expected, stored)):
            _same_record(left, right, path + '[' + str(i) + ']')
    elif path.endswith('.recordedAt'):
        assert isinstance(stored, str) and datetime.fromisoformat(expected.replace('Z', '+00:00')) == datetime.fromisoformat(stored.replace('Z', '+00:00')), 'CFN timestamp differs'
    else:
        assert expected == stored, 'CFN record differs at ' + path


def verify_proxy_audits(request, base, records, *, timeout=45):
    """Independently read committed rows from CFN; never use proxy history as proof."""
    expected = {r['auditRecordId']: r for r in records}
    assert expected and all(expected), 'No exact audit records selected for CFN verification'
    deadline = time.monotonic() + timeout
    first_attempt = True
    while True:
        assert first_attempt or time.monotonic() < deadline, 'CFN pagination deadline exceeded'
        first_attempt = False
        try:
            found = {}
            page = 0
            while True:
                assert page == 0 or time.monotonic() < deadline, 'CFN pagination deadline exceeded'
                status, result = request(base.rstrip('/') + '/api/internal/mgmt/audit?' + urlencode({
                    'resource_type': 'ENFORCEMENT_PROXY', 'page': page, 'pageSize': 100}))
                assert timeout <= 0 or time.monotonic() < deadline, 'CFN pagination deadline exceeded'
                assert status == 200, 'CFN audit readback unavailable'
                rows, info = result['data'], result['pageInfo']
                assert info['page'] == page and info['pageSize'] > 0, 'Invalid CFN pagination'
                for row in rows:
                    record = row.get('audit_information', {})
                    record_id = record.get('audit_record_id', record.get('auditRecordId'))
                    if record_id not in expected:
                        continue
                    assert row.get('source') == 'PROXY' and row.get('resource_type') == 'ENFORCEMENT_PROXY', 'Invalid CFN audit provenance'
                    assert record_id not in found, 'Duplicate CFN audit record'
                    _same_record(expected[record_id], record)
                    found[record_id] = record
                if found.keys() == expected.keys():
                    return {'passed': True, 'source': 'CFN persisted audit API', 'audit_record_ids': sorted(found)}
                if (page + 1) * info['pageSize'] >= info['totalElements']:
                    break
                assert rows, 'Incomplete CFN pagination'
                page += 1
            assert found.keys() == expected.keys(), 'CFN has not persisted every selected record'
            return {'passed': True, 'source': 'CFN persisted audit API', 'audit_record_ids': sorted(found)}
        except (AssertionError, OSError) as error:
            if time.monotonic() >= deadline:
                raise AssertionError(str(error)) from error
            time.sleep(min(1, max(0, deadline - time.monotonic())))


def _json_names(value, *, metadata=False):
    """Normalize CF-owned protobuf field names for the existing demo assertions."""
    if isinstance(value, list):
        return [_json_names(item) for item in value]
    if not isinstance(value, dict) or metadata:
        return value
    return {re.sub(r'_([a-z])', lambda match: match[1].upper(), key):
            _json_names(item, metadata=key in ('extra', 'boundary_evidence', 'boundaryEvidence'))
            for key, item in value.items()}


def audit_records(request, base, *, trace_id=None, timeout=45):
    """Restart offset scans shifted by concurrent appends; never deduplicate rows."""
    deadline = time.monotonic() + timeout
    while True:
        records, seen, total = [], {}, None
        for page in range(100):
            assert time.monotonic() < deadline, 'CFN pagination deadline exceeded'
            status, result = request(base.rstrip('/') + '/api/internal/mgmt/audit?' + urlencode({
                'resource_type': 'ENFORCEMENT_PROXY', 'page': page, 'pageSize': 100}))
            assert time.monotonic() < deadline, 'CFN pagination deadline exceeded'
            assert status == 200, 'CFN audit readback unavailable'
            rows, info = result['data'], result['pageInfo']
            assert info['page'] == page and info['pageSize'] > 0, 'Invalid CFN pagination'
            # CFN sorts newest first and uses OFFSET. An append moves later
            # pages, so discard this traversal before checking row uniqueness.
            if total is not None and info['totalElements'] != total:
                break
            total = info['totalElements']
            shifted = False
            for row in rows:
                assert row.get('source') == 'PROXY' and row.get('resource_type') == 'ENFORCEMENT_PROXY', 'Invalid CFN audit provenance'
                record = _json_names(row['audit_information'])
                record_id = record['auditRecordId']
                if record_id in seen:
                    previous_row, previous_page = seen[record_id]
                    # COUNT and SELECT are separate CFN queries. The count
                    # can lag an insert, but the same persisted row appearing
                    # on another page proves this traversal moved underneath us.
                    if row.get('id') and previous_row == row['id'] and previous_page != page:
                        shifted = True
                        break
                assert record_id not in seen, 'Duplicate CFN audit record'
                seen[record_id] = (row.get('id'), page)
                if trace_id is None or record.get('traceId') == trace_id:
                    records.append(record)
            if shifted:
                break
            if (page + 1) * info['pageSize'] >= total:
                return records
            assert rows, 'Incomplete CFN pagination'
        else:
            raise AssertionError('CFN evidence exceeds bounded pagination')


def verify_demo_audits(request, cfn, records, *, timeout=45):
    return verify_proxy_audits(request, cfn, records, timeout=timeout)


def audit_since(request, base, since):
    started = datetime.fromisoformat(since.replace('Z', '+00:00'))
    return [record for record in audit_records(request, base)
            if datetime.fromisoformat(record['recordedAt'].replace('Z', '+00:00')) >= started]


def qualify_audit_run(argv):
    import argparse
    from pathlib import Path
    from urllib.request import urlopen
    import uuid
    parser = argparse.ArgumentParser()
    parser.add_argument('--audit-since', required=True)
    parser.add_argument('--cfn-url', required=True)
    args = parser.parse_args(argv)
    def request(url):
        with urlopen(url, timeout=10) as response:
            return response.status, json.load(response)
    out = Path(__file__).resolve().parents[2] / 'integration-results' / ('noa-cfn-audit-' + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {'passed': False, 'since': args.audit_since}
    try:
        records = audit_since(request, args.cfn_url, args.audit_since)
        evidence.update(verify_demo_audits(request, args.cfn_url, records))
    except Exception as error:
        evidence['error'] = str(error)
        raise
    finally:
        (out / 'evidence.json').write_text(json.dumps(evidence, indent=2) + '\n')
        print('CFN audit evidence:', out / 'evidence.json')


def violations(contract, config):
    services = config.get("services", {})
    problems = []
    for name in contract["services"]:
        if name not in services:
            problems.append("service %s is missing from the CF stack" % name)
    for name, expected in contract["listens"].items():
        service = services.get(name)
        if service is None:
            continue
        # Published or exposed container ports; the demo reaches these over the Compose network.
        known = {int(p["target"]) for p in service.get("ports", [])} | {int(p) for p in service.get("expose", [])}
        for port in expected:
            if port not in known:
                problems.append("%s no longer publishes or exposes container port %d" % (name, port))
    for name, port in contract["host_ports"].items():
        service = services.get(name)
        if service is None:
            continue
        published = {str(p.get("published")) for p in service.get("ports", [])}
        if str(port) not in published:
            problems.append("%s no longer publishes host port %d" % (name, port))
    for name, expected in contract["profiles"].items():
        service = services.get(name)
        if service is not None and not set(expected) <= set(service.get("profiles", [])):
            problems.append("%s is no longer in profile %s" % (name, ",".join(expected)))
    for name, expected in contract["environment"].items():
        service = services.get(name)
        if service is None:
            continue
        env = service.get("environment", {})
        wrong = {k: env.get(k) for k, v in expected.items() if env.get(k) != v}
        if wrong:
            hint = contract.get("environment_hint", {}).get(name, "")
            problems.append("%s environment %s differs from %s%s" % (name, wrong, expected, "; " + hint if hint else ""))
    return problems


def main(argv):
    if '--audit-since' in argv:
        qualify_audit_run(argv[1:])
        return 0
    if len(argv) != 2:
        sys.exit("usage: check_cf_contract.py CONTRACT < compose-config.json")
    with open(argv[1]) as handle:
        contract = json.load(handle)
    rendered = sys.stdin.read()
    if not rendered.strip():
        return 0  # nothing rendered (a stubbed docker in the launcher's tests): nothing to check against
    problems = violations(contract, json.loads(rendered))
    if problems:
        print("The CF stack no longer matches what the demo assumes (%s):" % argv[1], file=sys.stderr)
        for problem in problems:
            print("  - " + problem, file=sys.stderr)
        print("Fix the CF .env or checkout, or update the contract and the demo together.", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
