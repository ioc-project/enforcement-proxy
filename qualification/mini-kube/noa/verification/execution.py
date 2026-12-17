# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Validate synchronous application execution receipts, independent of Observe."""


def assert_delta(before, after, roles, *, executed):
    roles = set(roles)
    assert roles and roles <= before.keys() and roles <= after.keys(), 'Incomplete independent application execution receipts'
    delta = {}
    for role in roles:
        first, last = before[role], after[role]
        for snapshot in (first, last):
            assert isinstance(snapshot, dict), 'Missing application execution receipt: ' + role
            assert isinstance(snapshot.get('instance_id'), str) and snapshot['instance_id'], 'Missing application process identity: ' + role
            assert type(snapshot.get('count')) is int and snapshot['count'] >= 0, 'Invalid application execution counter: ' + role
        assert first['instance_id'] == last['instance_id'], 'Application restarted during execution observation: ' + role
        delta[role] = last['count'] - first['count']
        assert delta[role] >= 0, 'Application execution counter reset: ' + role
        if executed:
            assert delta[role] > 0, 'Allowed request did not execute at real application: ' + role
        else:
            assert delta[role] == 0, 'A blocked/outage request reached a real protected application: ' + role
    return delta
