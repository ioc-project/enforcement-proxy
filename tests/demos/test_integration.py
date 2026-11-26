# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Integration contracts."""
import importlib.util
import sys
from pathlib import Path
import unittest
from unittest.mock import patch
import os
import subprocess
import tempfile
import json
import asyncio
import base64
import hashlib
import tomllib


ROOT = Path(__file__).resolve().parents[2]
VERIFICATION = ROOT / "demos/docker-compose/noa/verification"
sys.path.insert(0, str(VERIFICATION))


def load(name):
    spec = importlib.util.spec_from_file_location(name, VERIFICATION / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_identity():
    from deployment_identity import DeploymentIdentity
    return DeploymentIdentity("canonical-demo-mas", {
        "noa-caller": "canonical-caller", "noa-moderator": "canonical-moderator",
        "noa-planner": "canonical-moderator", "noa-schedule-agent": "canonical-schedule",
        "noa-itinerary-agent": "canonical-itinerary", "noa-concierge-agent": "canonical-concierge",
        "noa-mcp": "canonical-mcp", "noa-llm": "canonical-provider"})


def canonical_record(record):
    identity = test_identity()
    source, destination = identity.route(record["sourceAgentId"], record["destinationAgentId"])
    return {**record, "masId": identity.mas_id, "sourceAgentId": source, "destinationAgentId": destination}


class DemoEvidenceTest(unittest.TestCase):
    def test_native_execution_accepts_current_sdk_display_names_and_requires_every_completed_specialist(self):
        native = load('native_execution')
        spans = [{'ServiceName': 'noa-trip-planner-mas', 'StatusCode': 'Unset', 'SpanName': name}
                 for name in ('Schedule Agent.agent', 'Itinerary Agent.agent', 'Concierge Agent.agent', 'ChatOpenAI.chat')]
        spans.append({'ServiceName': 'noa-trip-planner-mcp', 'StatusCode': 'OK', 'SpanName': 'read_document.tool'})
        native.validate_native_execution(spans)
        for index in range(3):
            changed = json.loads(json.dumps(spans))
            changed[index]['StatusCode'] = 'Error'
            with self.assertRaises(AssertionError):
                native.validate_native_execution(changed)

    def setUp(self):
        self.identities = test_identity()

    def test_cfn_readback_requires_each_exact_record_and_follows_actual_row_pagination(self):
        spec = importlib.util.spec_from_file_location('demo_cf_contract', ROOT / 'scripts/demos/check_cf_contract.py')
        contract = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(contract)
        records = [{'auditRecordId': 'a', 'masId': 'mas', 'traceId': 'trace',
                    'recordedAt': '2026-11-05T12:00:00.123456Z',
                    'responseObservation': {'authorizationRecordId': 'authorization',
                                            'observedResponse': {'body': 'AAEC'}}},
                   {'auditRecordId': 'b', 'masId': 'mas', 'authorization': {}}]
        rows = [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                 'audit_information': {'audit_record_id': 'a', 'mas_id': 'mas', 'trace_id': 'trace',
                   'recorded_at': '2026-11-05T12:00:00.123456789Z',
                   'response_observation': {'authorization_record_id': 'authorization',
                                           'observed_response': {'body': 'AAEC'}}}},
                {'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                 'audit_information': {'audit_record_id': 'b', 'mas_id': 'mas', 'authorization': {}}}]
        def request(url):
            from urllib.parse import parse_qs, urlsplit
            query = parse_qs(urlsplit(url).query)
            self.assertEqual(query['resource_type'], ['ENFORCEMENT_PROXY'])
            page = int(query['page'][0])
            return 200, {'data': [rows[page]], 'pageInfo': {
                'page': page, 'pageSize': 1, 'pageCount': 1, 'totalElements': 2}}
        result = contract.verify_proxy_audits(request, 'http://cfn', records + [records[0]], timeout=1)
        self.assertEqual(result['audit_record_ids'], ['a', 'b'])
        for mutation in ('missing', 'duplicate', 'identity', 'body', 'variant'):
            broken = json.loads(json.dumps(rows))
            if mutation == 'missing':
                broken.pop()
            elif mutation == 'duplicate':
                broken.append(broken[0])
            elif mutation == 'identity':
                broken[0]['audit_information']['mas_id'] = 'other'
            elif mutation == 'body':
                broken[0]['audit_information']['response_observation']['observed_response']['body'] = 'AQ=='
            else:
                del broken[0]['audit_information']['response_observation']
            with self.subTest(mutation=mutation), self.assertRaises(AssertionError):
                contract.verify_proxy_audits(lambda url: (200, {'data': broken, 'pageInfo': {
                    'page': 0, 'pageSize': 100, 'pageCount': len(broken), 'totalElements': len(broken)}}),
                    'http://cfn', records, timeout=0)
        with self.assertRaises(AssertionError):
            contract.verify_proxy_audits(request, 'http://cfn', [], timeout=0)
        with self.assertRaises(AssertionError):
            contract.verify_proxy_audits(lambda url: (503, {}), 'http://cfn', records, timeout=0)

    def test_cfn_demo_verification_uses_only_independent_readback(self):
        spec = importlib.util.spec_from_file_location('demo_cf_contract', ROOT / 'scripts/demos/check_cf_contract.py')
        contract = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(contract)
        record = {'auditRecordId': 'current-run', 'authorization': {}}
        def request(url):
            self.assertIn('/api/internal/mgmt/audit?', url)
            return 200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                'audit_information': {'audit_record_id': 'current-run', 'authorization': {}}}],
                'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': 1}}
        self.assertTrue(contract.verify_demo_audits(request, 'http://cfn', [record], timeout=0)['passed'])

    def test_cfn_run_selection_uses_start_time_and_all_cfn_pages(self):
        spec = importlib.util.spec_from_file_location('demo_cf_contract', ROOT / 'scripts/demos/check_cf_contract.py')
        contract = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(contract)
        from unittest.mock import Mock
        old = {'auditRecordId': 'old', 'recordedAt': '2026-11-05T11:59:59Z'}
        current = {'auditRecordId': 'current', 'recordedAt': '2026-11-05T12:00:00Z'}
        def page(record, index):
            return 200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                'audit_information': record}], 'pageInfo': {'page': index, 'pageSize': 1, 'totalElements': 2}}
        request = Mock(side_effect=[page(current, 0), page(old, 1)])
        self.assertEqual(contract.audit_since(request, 'http://cfn', '2026-11-05T12:00:00+00:00'), [current])
        self.assertIn('page=1', request.call_args.args[0])
        with self.assertRaisesRegex(AssertionError, 'pagination'):
            contract.audit_since(Mock(return_value=(200, {'data': [], 'pageInfo': {
                'page': 0, 'pageSize': 100, 'totalElements': 101}})),
                'http://cfn', '2026-11-05T12:00:00Z')

    def test_cfn_audit_scan_restarts_when_appends_move_offset_pages(self):
        from scripts.demos import check_cf_contract as contract
        from urllib.parse import parse_qs, urlsplit
        pages = iter([
            (0, 3, ['a', 'b']), (1, 4, ['b', 'c']),
            (0, 4, ['new', 'a']), (1, 4, ['b', 'c']),
        ])
        def request(url):
            expected_page, total, ids = next(pages)
            self.assertEqual(int(parse_qs(urlsplit(url).query)['page'][0]), expected_page)
            return 200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                'audit_information': {'audit_record_id': value}} for value in ids],
                'pageInfo': {'page': expected_page, 'pageSize': 2, 'totalElements': total}}
        self.assertEqual([row['auditRecordId'] for row in contract.audit_records(request, 'http://cfn')],
                         ['new', 'a', 'b', 'c'])

    def test_cfn_audit_scan_still_rejects_duplicates_in_an_unchanged_listing(self):
        from scripts.demos import check_cf_contract as contract
        from urllib.parse import parse_qs, urlsplit
        def request(url):
            page = int(parse_qs(urlsplit(url).query)['page'][0])
            ids = [['a', 'b'], ['b', 'c']][page]
            return 200, {'data': [{'id': f'row-{page}-{value}', 'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                'audit_information': {'audit_record_id': value}} for value in ids],
                'pageInfo': {'page': page, 'pageSize': 2, 'totalElements': 4}}
        with self.assertRaisesRegex(AssertionError, 'Duplicate CFN audit record'):
            contract.audit_records(request, 'http://cfn')

    def test_cfn_audit_scan_restarts_when_count_precedes_a_page_shifting_insert(self):
        from scripts.demos import check_cf_contract as contract
        from urllib.parse import parse_qs, urlsplit
        pages = iter([
            (0, 3, ['a', 'b']), (1, 3, ['b', 'c']),
            (0, 4, ['new', 'a']), (1, 4, ['b', 'c']),
        ])
        def request(url):
            expected_page, total, ids = next(pages)
            self.assertEqual(int(parse_qs(urlsplit(url).query)['page'][0]), expected_page)
            return 200, {'data': [{'id': 'row-' + value, 'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                'audit_information': {'audit_record_id': value}} for value in ids],
                'pageInfo': {'page': expected_page, 'pageSize': 2, 'totalElements': total}}
        self.assertEqual([row['auditRecordId'] for row in contract.audit_records(request, 'http://cfn')],
                         ['new', 'a', 'b', 'c'])

    def test_cfn_audit_scan_bounds_restarts_under_continuous_appends(self):
        from scripts.demos import check_cf_contract as contract
        from urllib.parse import parse_qs, urlsplit
        clock = [0.0]
        def request(url):
            clock[0] += .2
            page = int(parse_qs(urlsplit(url).query)['page'][0])
            return 200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
                'audit_information': {'audit_record_id': str(page)}}],
                'pageInfo': {'page': page, 'pageSize': 1, 'totalElements': 10 + int(clock[0] * 10)}}
        with patch.object(contract.time, 'monotonic', side_effect=lambda: clock[0]):
            with self.assertRaisesRegex(AssertionError, 'deadline'):
                contract.audit_records(request, 'http://cfn', timeout=1)

    def test_readback_metadata_maps_are_exact_and_keep_literal_keys(self):
        spec = importlib.util.spec_from_file_location('demo_cf_contract', ROOT / 'scripts/demos/check_cf_contract.py')
        contract = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(contract)
        for field, wire in [('extra', 'extra'), ('boundaryEvidence', 'boundary_evidence')]:
            expected = {field: {'eventId': 'literal'}}
            contract._same_record(expected, {wire: {'eventId': 'literal'}})
            for changed in ({'eventId': 'literal', 'unexpected': 'value'}, {'event_id': 'literal'}):
                with self.subTest(field=field, changed=changed), self.assertRaises(AssertionError):
                    contract._same_record(expected, {wire: changed})
            with self.assertRaises(AssertionError):
                contract._same_record({field: {}}, {wire: {'unexpected': 'value'}})

    def test_readback_stops_after_selected_records_and_honors_pagination_deadline(self):
        spec = importlib.util.spec_from_file_location('demo_cf_contract', ROOT / 'scripts/demos/check_cf_contract.py')
        contract = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(contract)
        from unittest.mock import Mock
        row = {'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY',
               'audit_information': {'audit_record_id': 'wanted'}}
        request = Mock(return_value=(200, {'data': [row] + [
            {'audit_information': {'audit_record_id': 'old-' + str(i)}} for i in range(99)], 'pageInfo': {
            'page': 0, 'pageSize': 100, 'totalElements': 10001}}))
        contract.verify_proxy_audits(request, 'http://cfn', [{'auditRecordId': 'wanted'}], timeout=1)
        self.assertEqual(request.call_count, 1)
        def historical_page(url):
            from urllib.parse import parse_qs, urlsplit
            page = int(parse_qs(urlsplit(url).query)['page'][0])
            rows = [row] if page == 100 else [
                {'audit_information': {'audit_record_id': str(page * 100 + i)}} for i in range(100)]
            return 200, {'data': rows, 'pageInfo': {'page': page, 'pageSize': 100, 'totalElements': 10001}}
        request = Mock(side_effect=historical_page)
        contract.verify_proxy_audits(request, 'http://cfn', [{'auditRecordId': 'wanted'}], timeout=2)
        self.assertEqual(request.call_count, 101)
        def slow_page(url):
            clock[0] = 2
            return 200, {'data': [{'audit_information': {'audit_record_id': 'other'}}],
                         'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': 10001}}
        clock = [0]
        request = Mock(side_effect=slow_page)
        with patch.object(contract.time, 'monotonic', side_effect=lambda: clock[0]):
            with self.assertRaisesRegex(AssertionError, 'deadline'):
                contract.verify_proxy_audits(request, 'http://cfn', [{'auditRecordId': 'wanted'}], timeout=1)
        self.assertEqual(request.call_count, 1)
        request = Mock(return_value=(200, {'data': [{'source': 'PROXY', 'resource_type': 'ENFORCEMENT_PROXY', 'audit_information': {'audit_record_id': 'old', 'recorded_at': '2026-11-04T00:00:00Z'}}], 'pageInfo': {'page': 0, 'pageSize': 100, 'totalElements': 1}}))
        self.assertEqual(contract.audit_since(request, 'http://audit', '2026-11-05T00:00:00Z'), [])
        self.assertEqual(request.call_count, 1)

    def test_shadi_blocks_require_independent_ingress_and_a2a_evidence(self):
        enforcement = load("enforcement")
        snapshot = {role: {"instance_id": role, "count": 1} for role in
                    ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")}
        enforcement.assert_not_executed(snapshot, dict(snapshot))
        for changed in snapshot:
            with self.subTest(changed=changed):
                after = dict(snapshot, **{changed: {"instance_id": changed, "count": 2}})
                with self.assertRaises(AssertionError):
                    enforcement.assert_not_executed(snapshot, after)
        with self.assertRaises(AssertionError):
            enforcement.assert_not_executed({k: v for k, v in snapshot.items() if k != "moderator"},
                                           {k: v for k, v in snapshot.items() if k != "moderator"})

    def test_a_blocked_request_may_run_the_moderator_but_never_a_specialist(self):
        enforcement = load("enforcement")
        before = {role: {"instance_id": role, "count": 1} for role in
                  ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")}
        enforcement.assert_specialists_not_executed(before, dict(before, moderator={"instance_id": "moderator", "count": 2}))
        for role in ("schedule-agent", "itinerary-agent", "concierge-agent"):
            with self.subTest(role=role), self.assertRaises(AssertionError):
                enforcement.assert_specialists_not_executed(before, dict(before, **{role: {"instance_id": role, "count": 2}}))
        with self.assertRaises(AssertionError):
            enforcement.assert_specialists_not_executed({"moderator": 1}, {"moderator": 1})

    def test_positive_execution_needs_every_agent_to_have_run(self):
        audit = load("shadi_audit")
        before = {role: {"instance_id": role, "count": 1} for role in audit.COUNTERS}
        after = {role: {"instance_id": role, "count": 2} for role in audit.COUNTERS}
        self.assertEqual(audit.validate_execution(before, after), {role: 1 for role in audit.COUNTERS})
        for role in audit.COUNTERS:
            with self.subTest(role=role), self.assertRaises(AssertionError):
                audit.validate_execution(before, dict(after, **{role: before[role]}))

    def test_every_governed_route_needs_an_allow_authorization_and_a_linked_reply(self):
        audit = load("shadi_audit")

        def record(route, **fields):
            return canonical_record({"sourceAgentId": route[0], "destinationAgentId": route[1],
                    "returnedDisposition": "DISPOSITION_ACTION_ALLOW", **fields})

        complete = []
        for route in audit.ROUTES:
            complete += [record(route, authorization={"x": 1}), record(route, responseObservation={"x": 1})]
        with patch.object(audit, "audit_records", return_value=complete):
            evidence = audit.qualify_shadi_audits(["a" * 32], {}, self.identities)
        self.assertEqual(evidence["pairs"], [list(route) for route in audit.ROUTES])
        for missing in audit.ROUTES:
            without_authorization = [r for r in complete if not (r.get("authorization") and
                                     (r["sourceAgentId"], r["destinationAgentId"]) == self.identities.route(*missing))]
            without_reply = [r for r in complete if not (r.get("responseObservation") and
                             (r["sourceAgentId"], r["destinationAgentId"]) == self.identities.route(*missing))]
            blocked = [dict(r, returnedDisposition="DISPOSITION_ACTION_BLOCK") if r.get("authorization") and
                       (r["sourceAgentId"], r["destinationAgentId"]) == self.identities.route(*missing) else r for r in complete]
            for name, records in (("no authorization", without_authorization), ("no reply", without_reply), ("blocked", blocked)):
                with self.subTest(route=missing, case=name), patch.object(audit, "audit_records", return_value=records):
                    with self.assertRaises(AssertionError):
                        audit.qualify_shadi_audits(["a" * 32], {}, self.identities)


class DockerVerificationScopeTest(unittest.TestCase):
    def test_exact_project_service_container_is_selected_without_global_name_fallback(self):
        context = load("docker_context")
        with patch.dict(os.environ, {"COMPOSE_PROJECT_NAME": "owned-project"}, clear=True), \
                patch.object(context.subprocess, "check_output", return_value="owned-id\n") as command:
            self.assertEqual(context.container_for_service("agentbridge"), "owned-id")
        argv = command.call_args.args[0]
        self.assertIn("label=com.docker.compose.project=owned-project", argv)
        self.assertIn("label=com.docker.compose.service=agentbridge", argv)
        self.assertIn("label=com.docker.compose.oneoff=False", argv)
        for observed in ("", "one\ntwo\n"):
            with patch.dict(os.environ, {"COMPOSE_PROJECT_NAME": "owned-project"}, clear=True), \
                    patch.object(context.subprocess, "check_output", return_value=observed), self.assertRaises(ValueError):
                context.container_for_service("agentbridge")
        with patch.dict(os.environ, {}, clear=True), self.assertRaises(ValueError):
            context.container_for_service("agentbridge")


class DeploymentRecoveryReadinessTest(unittest.TestCase):
    services = ('noa', 'noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp')

    def exercise(self, states, *, timeout=8, adapter="envoy"):
        module = load('enforcement')
        identities = test_identity()
        now = [0.0]
        attempts, calls = [], []
        current = [None]
        def identifier(role, generation):
            return hashlib.sha256((role + "|" + generation).encode()).hexdigest()
        def run(argv, **options):
            calls.append(argv)
            self.assertGreater(options['timeout'], 0)
            self.assertLessEqual(options['timeout'], timeout - now[0])
            if argv[:2] == ['docker', 'ps'] and 'label=com.docker.compose.service=ioc-analytics-api' in argv:
                value = 'oxp-current\n'
            elif argv[:2] == ['docker', 'exec']:
                self.assertEqual(argv[2:5], ['oxp-current', 'python', '-c'])
                self.assertIn('/api/v1/cognition-store/findings', argv[5])
                self.assertIn('urlopen', argv[5])
                self.assertNotIn('POST', argv[5])
                row = current[0]
                if row.get('context_unready'):
                    row['consumed'] = True
                    raise subprocess.CalledProcessError(1, argv, stderr='secret must not escape')
                row['context_checked'] = True
                value = ''
            elif argv[:2] == ['docker', 'ps']:
                self.assertIn('--no-trunc', argv)
                self.assertIn('label=com.docker.compose.project=owned-project', argv)
                self.assertIn('label=com.docker.compose.oneoff=False', argv)
                if current[0] is None or current[0].get('consumed'):
                    current[0] = dict(states[min(len(attempts), len(states)-1)])
                    attempts.append(current[0])
                row = current[0]
                suffix = row.get('generation', 'old')
                if ((row.get('replace') and row.get('inspected'))
                        or row.get('replace_after_context') and row.get('context_checked')):
                    suffix = 'replacement'
                    row['consumed'] = True
                candidates = [(role, identifier(role, suffix), 'arbitrary-physical-' + str(index) if adapter == 'envoy' else role)
                              for index, role in enumerate(self.services)]
                if row.get('ambiguous'):
                    candidates.append(('noa-mcp', identifier('noa-mcp', 'duplicate'), 'another-physical-slot'))
                if row.get('short_id'):
                    role, full, native = candidates[0]
                    candidates[0] = (role, full[:12], native)
                row['candidates'] = candidates
                value = '\n'.join(json.dumps({'id': full, 'service': native}) for role, full, native in candidates)
            elif argv[:2] == ['docker', 'inspect']:
                row = current[0]
                row['inspected'] = True
                self.assertEqual(argv[2:], [full for role, full, native in row['candidates']])
                inspected = []
                for role, full, native in row['candidates']:
                    alias = 'noa-caller' if role == 'noa' else role
                    canonical, _ = identities.route(alias, alias)
                    key = 'MCP_SERVER_ID' if role == 'noa-mcp' else 'AGENT_ID'
                    inspected.append({'Id': identifier(role, 'stale') if row.get('stale_inspect') else full,
                        'Config': {'Labels': {'com.docker.compose.project': row.get('observed_project', 'owned-project'),
                                             'com.docker.compose.service': native,
                                             'com.docker.compose.oneoff': row.get('oneoff', 'False')},
                                   'Env': ['MAS_ID=' + row.get('mas_id', identities.mas_id),
                                           'WORKSPACE=' + row.get('workspace', 'default'), key + '=' + canonical]},
                        'State': {'Running': True, 'Health': {'Status': 'unhealthy' if row.get('unhealthy') == role else 'healthy'}}})
                value = json.dumps(inspected)
                if row.get('unhealthy') or row.get('ambiguous') or row.get('stale_inspect'):
                    row['consumed'] = True
            else:
                self.assertEqual(argv, ['bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), 'status'])
                self.assertEqual(options['env']['RUNTIME_ENV'], '/owner.env')
                self.assertNotIn('RUNTIME_STATE_DIRECTORY', options['env'])
                row = current[0]
                active = row.get('active', True)
                value = json.dumps({'controller_running': row.get('controller_running', True), 'deployments': [{
                    'project': 'owned-project', 'desired_project': row.get('desired_project', 'owned-project'),
                    'installation_env_valid': row.get('env_valid', True), 'active': active}]})
                if not active:
                    row['consumed'] = True
            return subprocess.CompletedProcess(argv, 0, value, 'secret must not escape')
        def sleep(seconds):
            now[0] += seconds
        with patch.dict(os.environ, {'RUNTIME_ENV': '/owner.env', 'COMPOSE_PROJECT_NAME': 'owned-project',
                                    'RUNTIME_STATE_DIRECTORY': '/stale-export'}, clear=True), \
                patch.object(module, 'ADAPTER', adapter), \
                patch.object(module, 'load_deployment_identity', return_value=identities), \
                patch.object(module.subprocess, 'run', side_effect=run), \
                patch.object(module.time, 'monotonic', side_effect=lambda: now[0]), \
                patch.object(module.time, 'sleep', side_effect=sleep):
            module.wait_deployment_ready(timeout=timeout)
        return attempts, calls

    def test_canonical_physical_slots_pass_with_batch_inspections_and_shadi_logical_slots_still_pass(self):
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter):
                attempts, calls = self.exercise([{}], adapter=adapter)
                self.assertEqual(len(attempts), 1)
                inspections = [call for call in calls if call[:2] == ['docker', 'inspect']]
                self.assertEqual(len(inspections), 3)
                self.assertTrue(all(len(call[2:]) == 6 for call in inspections))

    def test_ambiguous_or_stale_physical_ids_cannot_pass_and_recovery_is_reread(self):
        for state in ({'ambiguous': True}, {'stale_inspect': True}, {'replace_after_context': True}):
            with self.subTest(state=state):
                attempts, _ = self.exercise([state, {'generation': 'replacement'}])
                self.assertEqual(len(attempts), 2)
        for state in ({'short_id': True}, {'ambiguous': True}, {'stale_inspect': True},
                      {'mas_id': 'another-mas'}, {'workspace': 'another-workspace'},
                      {'observed_project': 'another-project'}, {'oneoff': 'True'}):
            with self.subTest(state=state), self.assertRaisesRegex(AssertionError, 'qualified demo readiness'):
                self.exercise([state], timeout=3)

    def test_healthy_workloads_do_not_pass_before_current_installation_is_active(self):
        attempts, calls = self.exercise([{'active': False}, {'active': True}])
        self.assertEqual(len(attempts), 2)
        self.assertTrue(all('up' not in call for call in calls))

    def test_active_healthy_deployment_waits_for_real_cognition_store_reads(self):
        attempts, calls = self.exercise([{'context_unready': True}, {}])
        self.assertEqual(len(attempts), 2)
        self.assertEqual(len([call for call in calls if call[:2] == ['docker', 'exec']]), 2)

    def test_all_six_workloads_must_be_healthy_and_replacements_are_reread(self):
        attempts, _ = self.exercise([{'unhealthy': 'noa-mcp'}, {'replace': True}, {'generation': 'replacement'}])
        self.assertEqual(len(attempts), 3)

    def test_status_for_unrelated_desired_project_or_invalid_owner_cannot_pass(self):
        for state in ({'desired_project': 'another-project'}, {'env_valid': False}, {'controller_running': False}):
            with self.subTest(state=state), self.assertRaisesRegex(AssertionError, 'qualified demo readiness'):
                self.exercise([state], timeout=3)

    def test_native_exec_failure_identifies_process_exit_instead_of_only_sdk_warnings(self):
        module = load('sdk_events')
        failed = subprocess.CompletedProcess([], 137, '', 'dependency warning')
        with patch.object(module, 'container_for_service', return_value='current-specialist'), \
                patch.object(module.subprocess, 'run', return_value=failed), \
                self.assertRaisesRegex(AssertionError, 'returncode=137'):
            module.in_container('unused', [])

    def test_unqualified_recovery_fails_within_bound_without_business_retries(self):
        for state in ({'active': False}, {'context_unready': True}):
            with self.subTest(state=state), self.assertRaisesRegex(AssertionError, 'qualified demo readiness') as failure:
                self.exercise([state], timeout=3)
            self.assertNotIn('secret', str(failure.exception))


class IndependentApplicationExecutionTest(unittest.TestCase):
    def test_wrapper_counts_actual_execution_entry_including_failed_attempts(self):
        source = ROOT / "demos/docker-compose/noa/runtime/noa_demo/execution.py"
        spec = importlib.util.spec_from_file_location("noa_execution_wrapper", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)

        class App:
            routes = {}
            def get(self, path):
                def register(handler):
                    self.routes[path] = handler
                    return handler
                return register

        class Specialist:
            async def answer(self, question, delegated_task=None):
                # Receipt must exist before the application starts any work.
                self.observed = snapshot()["count"]
                if question == "fail":
                    raise RuntimeError("application failed")
                return (question, delegated_task)

        app = App()
        module.instrument(app, Specialist)
        snapshot = app.routes["/execution-count"]
        initial = snapshot()
        agent = Specialist()
        self.assertEqual(initial["count"], 0)
        self.assertTrue(initial["instance_id"])
        self.assertEqual(asyncio.run(agent.answer("unchanged", delegated_task="task")), ("unchanged", "task"))
        self.assertEqual(agent.observed, 1)
        with self.assertRaisesRegex(RuntimeError, "application failed"):
            asyncio.run(agent.answer("fail"))
        self.assertEqual(agent.observed, 2)
        self.assertEqual(snapshot(), {"instance_id": initial["instance_id"], "count": 2})

    def test_negative_evidence_rejects_executions_restarts_and_missing_receipts(self):
        execution = load("execution")
        before = {"schedule-agent": {"instance_id": "original", "count": 4}}
        execution.assert_delta(before, before, ("schedule-agent",), executed=False)
        for after in (
            {"schedule-agent": {"instance_id": "original", "count": 5}},
            {"schedule-agent": {"instance_id": "restarted", "count": 4}},
            {"schedule-agent": {"instance_id": "original", "count": 3}},
            {"schedule-agent": {"count": 4}}, {},
            {"schedule-agent": {"instance_id": "original", "count": True}},
        ):
            with self.subTest(after=after), self.assertRaises(AssertionError):
                execution.assert_delta(before, after, ("schedule-agent",), executed=False)
        with self.assertRaises(AssertionError):
            execution.assert_delta(before, before, ("schedule-agent",), executed=True)
        self.assertEqual(execution.assert_delta(before, {"schedule-agent": {"instance_id": "original", "count": 5}},
                                                ("schedule-agent",), executed=True), {"schedule-agent": 1})

    def test_compose_envoy_reads_application_receipts_without_observe(self):
        enforcement = load("enforcement")
        snapshot = {"instance_id": "app-process", "count": 3}
        with patch.object(enforcement, "container_for_service", side_effect=lambda service: "owned-" + service), \
                patch.object(enforcement.subprocess, "check_output", return_value=json.dumps(snapshot)) as command, \
                patch.object(enforcement.time, "sleep", side_effect=AssertionError("must not await telemetry")), \
                patch.object(enforcement, "ADAPTER", "envoy"):
            actual = enforcement.counters()
        self.assertEqual(actual, {role: snapshot for role in ("moderator", *enforcement.SPECIALISTS)})
        for invocation in command.call_args_list:
            self.assertIn("/execution-count", invocation.args[0][-1])
            self.assertNotIn("clickhouse-client", invocation.args[0])


class ManagedDependencyFaultTest(unittest.TestCase):
    def test_managed_process_is_resumed_after_a_failed_request_without_restarting_its_container(self):
        module = load('outage')
        with patch.object(module.subprocess, 'run') as run:
            with self.assertRaisesRegex(RuntimeError, 'probe failed'):
                with module.temporarily_unavailable('verifier-id', managed=True):
                    raise RuntimeError('probe failed')
        self.assertEqual([call.args[0] for call in run.call_args_list], [
            ['docker', 'kill', '--signal', 'STOP', 'verifier-id'],
            ['docker', 'kill', '--signal', 'CONT', 'verifier-id'],
        ])

    def test_external_dependency_stops_and_restores_without_touching_managed_components(self):
        module = load('outage')
        with patch.object(module.subprocess, 'run') as run:
            with module.temporarily_unavailable('cfn-id'):
                pass
        self.assertEqual([call.args[0] for call in run.call_args_list], [
            ['docker', 'stop', 'cfn-id'], ['docker', 'start', 'cfn-id'],
        ])


class ShadiOutageCorrelationTest(unittest.TestCase):
    def setUp(self):
        source = ROOT / "demos/mini-kube/noa/verification/shadi.py"
        spec = importlib.util.spec_from_file_location("mini_shadi_outage", source)
        self.module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.module)
        self.identities = test_identity()
        self.traceparent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        self.record = {"auditRecordId": "cf-unavailable-authorization", "traceId": "a" * 32,
                       "spanId": "b" * 16, "sourceAgentId": "noa-caller", "destinationAgentId": "noa-planner",
                       "authorization": {"evaluationId": "request-1", "messageId": "message-1",
                                         "sendTraceId": "a" * 32, "sendSpanId": "c" * 16},
                       "degradationReason": "posture=fail_closed trigger=cf_unreachable"}
        self.record = canonical_record(self.record)
        self.snapshot = {role: {"instance_id": role, "count": 2} for role in self.module.COUNTERS}

    def test_outage_requires_request_correlated_cf_failure_authorization(self):
        self.module.assert_outage(503, [self.record], self.traceparent, self.snapshot, self.snapshot, self.identities)
        for replacement in ({"traceId": "c" * 32}, {"spanId": "c" * 16}, {"authorization": None},
                            {"sourceAgentId": "unrelated"}, {"destinationAgentId": "unrelated"},
                            {"degradationReason": "posture=fail_closed trigger=authorization_deadline"},
                            {"degradationReason": ""}):
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                self.module.assert_outage(500, [{**self.record, **replacement}], self.traceparent, self.snapshot, self.snapshot, self.identities)
        with self.assertRaises(AssertionError):
            self.module.assert_outage(500, [], self.traceparent, self.snapshot, self.snapshot, self.identities)
        with self.assertRaises(AssertionError):
            self.module.assert_outage(200, [self.record], self.traceparent, self.snapshot, self.snapshot, self.identities)

    def test_authorization_keeps_proposed_activity_separate_from_trusted_host_send(self):
        # Host::dispatch_with_deadline uses the input as the parent of its send
        # span. The journal keeps the proposal in record.spanId and the real
        # child send span in authorization.sendSpanId.
        self.module.assert_outage(503, [self.record], self.traceparent, self.snapshot, self.snapshot, self.identities)
        for authorization in (
            {"evaluationId": "request-1"},
            {**self.record["authorization"], "sendTraceId": "d" * 32},
            {**self.record["authorization"], "sendSpanId": "b" * 16},
            {**self.record["authorization"], "sendSpanId": "0" * 16},
            {**self.record["authorization"], "sendSpanId": "invalid"},
        ):
            with self.subTest(authorization=authorization), self.assertRaises(AssertionError):
                self.module.assert_outage(503, [{**self.record, "authorization": authorization}],
                                          self.traceparent, self.snapshot, self.snapshot, self.identities)

    def test_outage_rejects_unrelated_application_errors_and_counter_resets(self):
        # HTTP failure plus unchanged counters is insufficient without the matching authorization.
        with self.assertRaises(AssertionError):
            self.module.assert_outage(500, [], self.traceparent, self.snapshot, self.snapshot, self.identities)
        after = {**self.snapshot, "schedule-agent": {"instance_id": "new-process", "count": 2}}
        with self.assertRaises(AssertionError):
            self.module.assert_outage(503, [self.record], self.traceparent, self.snapshot, after, self.identities)


class ComposeOutageEvidenceTest(unittest.TestCase):
    def setUp(self):
        self.identities = test_identity()

    def test_cf_outage_needs_marked_classified_decision_not_an_unrelated_http_error(self):
        enforcement = load("enforcement")
        marker = "noa-outage-" + "a" * 32
        record = {"auditRecordId": "cf-failed", "sourceAgentId": "noa-moderator", "destinationAgentId": "noa-llm",
                  "traceId": "b" * 32, "spanId": "c" * 16,
                  "submittedForm": {"body": base64.b64encode(("prompt " + marker).encode()).decode()},
                  "appliedOutcome": "APPLIED_OUTCOME_DEGRADED", "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED",
                  "degradationReason": "posture=fail_closed trigger=cf_timeout"}
        record = canonical_record(record)
        self.assertEqual(enforcement.assert_envoy_cf_outage(503, [record], marker, self.identities), [record])
        for fields in ({"degradationReason": ""}, {"destinationAgentId": "unrelated"},
                       {"upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"},
                       {"submittedForm": {"body": base64.b64encode(b"another request").decode()}},
                       {"submittedForm": {**record["submittedForm"], "truncated": True}}):
            with self.subTest(fields=fields), self.assertRaises(AssertionError):
                enforcement.assert_envoy_cf_outage(500, [{**record, **fields}], marker, self.identities)
        with self.assertRaises(AssertionError):
            enforcement.assert_envoy_cf_outage(500, [], marker, self.identities)
        with self.assertRaises(AssertionError):
            enforcement.assert_envoy_cf_outage(200, [record], marker, self.identities)


    def test_context_dependency_failure_requires_a_correlated_held_request(self):
        enforcement = load("enforcement")
        record = {"sourceAgentId": "noa-moderator", "destinationAgentId": "noa-schedule-agent",
                  "authorization": {"evaluationId": "outage-request"},
                  "extra": {"ioc.observe.session_id": "native-outage-session"},
                  "returnedDisposition": "DISPOSITION_ACTION_BLOCK"}
        record = canonical_record(record)
        self.assertEqual(enforcement.assert_context_outage([record], "shadi", session="native-outage-session", identities=self.identities), [record])
        for data, session in (([], "native-outage-session"), ([record], "unrelated-session"), ([record], None),
                              ([{**record, "returnedDisposition": "DISPOSITION_ACTION_ALLOW"}], "native-outage-session")):
            with self.subTest(data=data, session=session, identities=self.identities), self.assertRaises(AssertionError):
                enforcement.assert_context_outage(data, "shadi", session=session, identities=self.identities)


    def context_ingress_records(self):
        authorization = {"evaluationId": "outage-eval", "messageId": "outage-msg",
                         "sendTraceId": "a" * 32, "sendSpanId": "c" * 16}
        auth = {"auditRecordId": "context-auth", "traceId": "a" * 32, "spanId": "b" * 16,
                "sourceAgentId": "noa-caller", "destinationAgentId": "noa-planner", "authorization": authorization,
                "returnedDisposition": "DISPOSITION_ACTION_UNSPECIFIED", "degradationReason": "posture=fail_closed trigger=cf_error"}
        reply = {"auditRecordId": "context-reply", "traceId": "a" * 32, "spanId": "b" * 16,
                 "sourceAgentId": "noa-caller", "destinationAgentId": "noa-planner", "degradationReason": "posture=fail_closed trigger=cf_error",
                 "responseObservation": {"authorizationRecordId": "context-auth", "authorization": dict(authorization),
                                         "errorCode": "authorization_unavailable"}}
        return [canonical_record(auth), canonical_record(reply)]

    def test_context_outage_ingress_needs_exact_authorization_and_classified_linked_reply(self):
        enforcement = load("enforcement")
        records = self.context_ingress_records()
        parent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        self.assertEqual(enforcement.assert_context_outage(records, "shadi", traceparent=parent, identities=self.identities), records)
        auth, reply = records
        for invalid in (
            [], [auth], [reply],
            [{**auth, "spanId": "d" * 16}, reply],
            [{**auth, "authorization": None}, reply],
            [{**auth, "degradationReason": "posture=fail_closed trigger=cf_unreachable"}, reply],
            [auth, {**reply, "spanId": "d" * 16}],
            [auth, {**reply, "responseObservation": {**reply["responseObservation"], "authorizationRecordId": "unrelated"}}],
            [auth, {**reply, "responseObservation": {**reply["responseObservation"], "errorCode": "transport_error"}}],
            [auth, {**reply, "responseObservation": {**reply["responseObservation"], "authorization": {**auth["authorization"], "messageId": "unrelated"}}}],
        ):
            with self.subTest(invalid=invalid), self.assertRaises(AssertionError):
                enforcement.assert_context_outage(invalid, "shadi", traceparent=parent, identities=self.identities)

    def test_context_ingress_without_session_queries_exact_trace_and_forbids_moderator_execution(self):
        enforcement = load("enforcement")
        records = self.context_ingress_records()
        parent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        with patch.object(enforcement, "ADAPTER", "shadi"), \
                patch.object(enforcement, "audit_records", return_value=records) as audit, \
                patch.object(enforcement, "recent_records", side_effect=AssertionError("unrelated fallback")), \
                patch.object(enforcement, "session_trace_ids", side_effect=AssertionError("no native session exists")):
            self.assertEqual(enforcement.wait_context_outage({}, "noa-outage-" + "e" * 32, parent, self.identities), records)
        audit.assert_called_once_with("a" * 32)
        before = {role: {"instance_id": role, "count": 1} for role in ("moderator", *enforcement.SPECIALISTS)}
        enforcement.assert_context_not_executed(before, before, records, self.identities)
        with self.assertRaises(AssertionError):
            enforcement.assert_context_not_executed(before, {**before, "moderator": {"instance_id": "moderator", "count": 2}}, records, self.identities)

    def test_stopped_verifier_requires_a_request_bound_trusted_host_failure_receipt(self):
        enforcement = load("enforcement")
        request = {"destination": "planner-transport", "body": json.dumps({"question": "safe", "thread_id": "probe", "debugging": False}),
                   "activity": {"trace_id": "a" * 32, "span_id": "b" * 16}, "decision_deadline_ms": 1800000000000}
        control = {"request": request, "reply": {"response": json.dumps({"session_id": "native-control", "final_answer": "safe answer"})}}
        failed = {"request": {**request, "activity": {"trace_id": "c" * 32, "span_id": "d" * 16}},
                  "reply": {"error": "authorization_unavailable"}}
        enforcement.assert_sender_unavailable(control, failed)
        for bad in ({**failed, "reply": {"error": "transport_error"}},
                    {**failed, "reply": {"error": "HTTP 500"}},
                    {**failed, "reply": {"response": "generic application error"}},
                    {**failed, "request": {**failed["request"], "destination": "wrong-peer"}},
                    {**failed, "request": {**failed["request"], "activity": request["activity"]}},
                    {**failed, "request": {**failed["request"], "activity": {"trace_id": "0" * 32, "span_id": "0" * 16}}}):
            with self.subTest(bad=bad), self.assertRaises(AssertionError):
                enforcement.assert_sender_unavailable(control, bad)
        with self.assertRaises(AssertionError):
            enforcement.assert_sender_unavailable({**control, "reply": {"error": "authorization_unavailable"}}, failed)


def load_e2e_module():
    script = Path(__file__).parents[2] / "scripts" / "integration" / "envoy_composition_e2e.py"
    spec = importlib.util.spec_from_file_location("envoy_composition_e2e", script)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class EnvoyCompositionE2ETest(unittest.TestCase):
    def test_each_generated_traceparent_is_valid_and_unique(self):
        e2e = load_e2e_module()
        first = e2e.new_traceparent()
        second = e2e.new_traceparent()

        self.assertRegex(first, e2e.TRACEPARENT)
        self.assertRegex(second, e2e.TRACEPARENT)
        self.assertNotEqual(first, second)

    def test_denied_path_must_not_increment_any_upstream_counter(self):
        e2e = load_e2e_module()
        before = {"/inbound-allow": 1}
        e2e.assert_upstream_delta(before, dict(before), "/block", False)
        for after in ({"/inbound-allow": 1, "/block": 1}, {"/inbound-allow": 2}):
            with self.assertRaisesRegex(AssertionError, "independent upstream"):
                e2e.assert_upstream_delta(before, after, "/block", False)

    def test_allow_requires_exactly_one_call_on_the_expected_path(self):
        e2e = load_e2e_module()
        e2e.assert_upstream_delta({}, {"/inbound-allow": 1}, "/inbound-allow", True)
        for after in ({}, {"/inbound-allow": 2}, {"/outbound-allow": 1}):
            with self.assertRaises(AssertionError):
                e2e.assert_upstream_delta({}, after, "/inbound-allow", True)

    def test_final_record_rejects_wrong_upstream_or_fabricated_cf_identity(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time", "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED"}
        expected = {"upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED", "returnedDisposition": "DISPOSITION_ACTION_UNSPECIFIED"}
        e2e.assert_final_record(record, expected)
        for bad in ({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"},
                    {**record, "decidingCfIdentity": "invented"}):
            with self.assertRaises(AssertionError):
                e2e.assert_final_record(bad, expected)

    def test_attempted_transport_failure_cannot_be_reported_completed(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time",
                  "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
                  "appliedOutcome": "APPLIED_OUTCOME_ALLOWED",
                  "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_ATTEMPTED"}
        expected = {key: value for key, value in record.items()
                    if key not in ("auditRecordId", "recordedAt")}
        e2e.assert_final_record(record, expected)
        with self.assertRaisesRegex(AssertionError, "upstreamInvocation"):
            e2e.assert_final_record({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"}, expected)

    def test_duplicate_records_fail_even_if_outcome_matches(self):
        e2e = load_e2e_module()
        with patch.object(e2e, "records", return_value=[{}, {}]):
            with self.assertRaisesRegex(AssertionError, "duplicate"):
                e2e.wait_for_outcome("unused", e2e.new_traceparent(), "APPLIED_OUTCOME_BLOCKED")

    def test_missing_or_nonzero_cfn_audit_metrics_fail(self):
        e2e = load_e2e_module()
        zero = [{"name": "listener." + name, "value": 0} for name in e2e.CFN_AUDIT_METRICS]
        with patch.object(e2e, "stats", return_value=zero):
            self.assertEqual(len(e2e.cfn_audit_metrics("unused")), 3)
        for bad in (zero[:-1], zero + [{"name": "other." + e2e.CFN_AUDIT_METRICS[0], "value": 1}]):
            with patch.object(e2e, "stats", return_value=bad):
                with self.assertRaises(AssertionError):
                    e2e.cfn_audit_metrics("unused")

    def test_fixture_readback_preserves_all_final_records_and_filters_exact_trace(self):
        e2e = load_e2e_module()
        records = [{'auditRecordId': 'one', 'traceId': 'a' * 32},
                   {'auditRecordId': 'two', 'traceId': 'b' * 32}]
        with patch.object(e2e, 'read_json', return_value={'records': records}):
            self.assertEqual(e2e.records('http://fixture/audit-records'), records)
            self.assertEqual(e2e.records('http://fixture/audit-records', 'a' * 32), records[:1])


@unittest.skipUnless(sys.platform == "linux" and os.geteuid() == 0,
                     "requires a Linux root container to reproduce runner ownership")
class CredentialCleanupTest(unittest.TestCase):
    def test_runner_can_remove_credentials_even_when_setup_fails(self):
        source = Path(__file__).parents[2] / "scripts/integration/credential_setup.py"
        spec = importlib.util.spec_from_file_location("credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        for fail in (False, True):
            with self.subTest(fail=fail), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                root.chmod(0o755)
                os.chown(root, 1001, 1001)
                credentials = root / "credentials"
                credentials.mkdir()
                os.chown(credentials, 1001, 1001)
                setup = root / "setup.py"
                setup.write_text(
                    "import os\nfrom pathlib import Path\n"
                    f"p = Path({str(credentials)!r}) / 'outage'\n"
                    "p.mkdir()\n(p / 'extensions.cnf').write_text('fixture')\n"
                    "key = p / 'client.key'\nkey.write_text('test-key')\n"
                    "key.chmod(0o600)\nos.chown(key, 65532, 65532)\n"
                    + ("raise RuntimeError('setup failed')\n" if fail else "")
                )
                if fail:
                    with self.assertRaisesRegex(RuntimeError, "setup failed"):
                        module.setup_credentials(setup, credentials, 1001, 1001)
                else:
                    module.setup_credentials(setup, credentials, 1001, 1001)
                key = credentials / "outage/client.key"
                self.assertEqual(key.stat().st_uid, 65532)
                self.assertEqual(key.stat().st_mode & 0o777, 0o600)
                result = subprocess.run(
                    [sys.executable, "-c",
                     "import os,shutil,sys; os.setgid(1001); os.setuid(1001); shutil.rmtree(sys.argv[1])",
                     str(credentials)], capture_output=True, text=True,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertFalse(credentials.exists())


class MCPDependencyTest(unittest.TestCase):
    def test_fork_revision_matches_the_lockfile_and_dependency_contract(self):
        crate = ROOT / "crates/ioc-slim-mcp-host"
        manifest = tomllib.loads((crate / "Cargo.toml").read_text())
        dependency = manifest["dependencies"]["agntcy-slim-mcp-transport"]
        self.assertEqual(dependency["git"], "https://github.com/copasseron/slim-mcp-rust.git")
        self.assertRegex(dependency["rev"], r"^[0-9a-f]{40}$")
        self.assertNotIn("branch", dependency)
        self.assertFalse(manifest["package"]["publish"])
        lock = tomllib.loads((crate / "Cargo.lock").read_text())
        transport = next(package for package in lock["package"]
                         if package["name"] == "agntcy-slim-mcp-transport")
        self.assertEqual(transport["source"],
                         f'git+{dependency["git"]}?rev={dependency["rev"]}#{dependency["rev"]}')
        contract = (crate / "README.md").read_text()
        self.assertIn(dependency["rev"], contract)
        self.assertIn("https://github.com/agntcy/slim-mcp-rust/pull/48", contract)
        self.assertIn("closed and unmerged", contract)
        self.assertIn("experimental fork", contract)
        self.assertIn("No upstream acceptance or release date is claimed", contract)
        self.assertIn("real CF/OXP", contract)


if __name__ == "__main__":
    unittest.main()
