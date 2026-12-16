# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Use the native OpenShell campaign with v2 onboarding and real external CF."""

from pathlib import Path
import json
import secrets
import subprocess
import sys
import time
from unittest.mock import patch
import uuid

import yaml

from run import HERE, platform, run, until, management, Setup
from ioc_proxy_cli.errors import SetupError

sys.path.insert(0, str(HERE.parent))
from openshell.campaign import Campaign, assert_effect, http


class Proof(Campaign):
    def port(self, service, number):
        return run(*self.dc, 'port', 'ioc-scale-' + service, str(number)).split(':')[-1]

    def launcher(self, action, check=True):
        if action == 'down':
            if hasattr(self, 'cli') and (self.cli.config.state / 'installation.json').is_file():
                self.cli.down()
                print('PASS retired')
            return subprocess.CompletedProcess([], 0)
        print('native launch', self.project)
        env = self.gateway.settings() | {
            'OPERATOR_DOCKER_IMAGE': self.images['operator'],
            'OPENSHELL_MIDDLEWARE_IMAGE': self.images['middleware'],
            'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true',
            'CF_ENFORCEMENT_TIMEOUT': '2s',
            'MAX_MEDIATED_BODY_BYTES': '65536',
            'AUDIT_CAPTURE_MAX_BYTES': '4096',
        }
        data = dict(
            version=2,
            name=self.project,
            runtime=dict(type='docker-compose', file=str(self.app)),
            proxy=dict(adapter='openshell', images='local', environment=env),
            fabric=dict(
                enforcement_address='host.docker.internal:' + self.port('cfn-svc', 9003),
                management_url='http://127.0.0.1:' + self.port('cf-mgmt-svc', 9000),
                cfn_name='default-cfn',
            ),
            mas=dict(mode='register'),
            agents=[dict(key=k, name=k, service=k) for k in ('caller', 'peer')],
            providers=[dict(key='model', name='model', setting='AI_GATEWAY_BASE_URL')],
            mcp_servers=[
                dict(
                    key='tools',
                    name='tools',
                    service='tools',
                    transport='streamable-http',
                    config={'url': 'http://tools:8080/mcp'},
                )
            ],
        )
        path = self.directory / 'ioc.yaml'
        bad = dict(
            data, agents=data['agents'] + [dict(key='unexpected', name='unexpected', service='caller')]
        )
        path.write_text(yaml.safe_dump(bad))
        try:
            Setup(path).plan()
        except SetupError:
            pass
        else:
            raise AssertionError('accepted shared OpenShell caller')
        path.write_text(yaml.safe_dump(data))
        self.cli = setup = Setup(path)
        self.state = setup.config.state / 'runtime'

        report = setup.doctor()
        assert report['ready'] and any(c['name'] == 'openshell_trust' and c['ok'] for c in report['checks'])
        print('PASS OpenShell preflight')
        until(lambda: management.bind_workspace(setup.config))
        identity = setup.run('register')
        assert identity == setup.run('register')
        self.members = m = json.loads((setup.config.state / 'registration.json').read_text())['ids']
        self.mas = setup.identity()['mas_id']
        rules = [
            dict(
                id='caller_' + k,
                effect='DENY' if k == 'model' else 'ALLOW',
                sources=[m['caller']],
                destinations=[m[k]],
                reason='qualification',
            )
            for k in ['peer', 'tools', 'model']
        ]
        Path('policy.json').write_text(json.dumps({'mas': [{'mas_id': self.mas, 'rules': rules}]}))
        Path('policy.json').chmod(0o644)
        run(*self.dc, 'up', '-d', 'ce')
        with patch.dict(setup.config.data, ce=dict(mode='existing', address='ce:18001')):
            until(lambda: management.associate(setup.config, health_check=lambda ce: None))
        print('PASS real CF registration and CE')
        setup.up()
        print('PASS up')
        return subprocess.CompletedProcess([], 0)

    def check(self):
        before = self.sandboxes.copy()
        self.cli.up()
        self.refresh()
        assert self.sandboxes == before
        self.cli.status()
        print('PASS repeated up')
        audit = (
            'http://127.0.0.1:' + self.port('cfn-svc', 9002) + '/api/internal/mgmt/audit?page=0&pageSize=100'
        )
        traces = []
        for proto, dest in [('a2a', 'peer'), ('mcp', 'tools'), ('llm', 'model')]:
            tid = uuid.uuid4().hex
            traces.append(tid)
            sid = uuid.uuid4().hex[:16]
            count = self.counter(proto)
            response = self.native('caller', 'call', proto, tid, sid)
            print('probe', proto, response['result'].get('status'), tid)
            assert_effect(count, self.counter(proto), proto, int(dest != 'model'))
            for _ in range(35):
                records = [
                    (r['source'], r['audit_information'])
                    for r in http(audit)['data']
                    if r['audit_information'].get('trace_id') == tid
                ]
                if len(records) >= (2 if dest == 'model' else 3):
                    break
                time.sleep(0.4)
            print(
                [
                    (
                        s,
                        r.get('outcome'),
                        r.get('returned_disposition'),
                        r.get('applied_outcome'),
                        r.get('upstream_invocation'),
                    )
                    for s, r in records
                ]
            )
            for s, r in records:
                assert (
                    r['source_agent_id'] == self.members['caller']
                    and r['destination_agent_id'] == self.members[dest]
                    and r['mas_id'] == self.mas
                    and r['span_id'] == sid
                )
            (cf,) = [r for s, r in records if s == 'CFN']
            assert cf['ce_invoked'] and cf['outcome'] == (
                'DECISION_DENY' if dest == 'model' else 'DECISION_ALLOW'
            )
            assert any(
                s == 'PROXY'
                and r.get('returned_disposition')
                == ('DISPOSITION_ACTION_BLOCK' if dest == 'model' else 'DISPOSITION_ACTION_ALLOW')
                for s, r in records
            )
            if dest == 'model':
                assert response['result']['status'] == 403
            print('PASS', proto)
        return dict(traces=traces, allow=2, block=1)


def exercise(root):
    dc = ['docker', 'compose', '-p', 'oscf' + secrets.token_hex(5), '-f', 'compose.json']
    platform()
    try:
        run(*dc, 'up', '-d', '--wait', 'ioc-scale-cfn-svc')
        (root / 'owner').mkdir()
        campaign = Proof(root / 'owner', root)
        campaign.dc = dc
        try:
            campaign.prepare()
            evidence = campaign.check()
        finally:
            campaign.close()
        assert campaign.report['retired_inventory'] == []
        client = management.Management.for_config(campaign.cli.config)
        workspace = management.workspace(campaign.cli.config, client)
        assert (
            client.call(f'/api/workspaces/{workspace}/multi-agentic-systems/{campaign.mas}')['id']
            == campaign.mas
        )
        return {'openshell': [evidence]}
    finally:
        run(*dc, 'down', '--volumes')
