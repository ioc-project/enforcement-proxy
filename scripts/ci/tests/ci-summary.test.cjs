// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { evaluate } = require('../ci-summary.cjs');

const context = { eventName: 'pull_request', repo: { owner: 'ioc-project', repo: 'enforcement-proxy' }, payload: { pull_request: { number: 381 } } };
const check = (name, conclusion, status = 'completed') => ({ name, conclusion, status });

test('only the authorized PR can tolerate known infrastructure failures', () => {
  const runs = [check('Go test', 'failure')];
  assert.equal(evaluate(runs, context).optional.length, 1);
  assert.equal(evaluate(runs, context).failed.length, 0);
  const otherPR = { ...context, payload: { pull_request: { number: 382 } } };
  assert.equal(evaluate(runs, otherPR).failed.length, 1);
  assert.equal(evaluate(runs, { ...context, eventName: 'merge_group' }).failed.length, 1);
  assert.equal(evaluate(runs, { ...context, repo: { owner: 'someone', repo: 'fork' } }).failed.length, 1);
});

test('new failures and cancellation remain blocking, including tooling', () => {
  const result = evaluate([check('new check', 'failure'), check('Go test', 'cancelled'), check('Workflow and script checks', 'failure')], context);
  assert.equal(result.failed.length, 3);
});

test('pending checks are awaited and successful, neutral and skipped are accepted', () => {
  const result = evaluate([check('Go test', null, 'in_progress'), check('ci-summary', null, 'in_progress'),
    check('one', 'success'), check('two', 'neutral'), check('three', 'skipped')], context);
  assert.deepEqual(result.pending.map(c => c.name), ['Go test']);
  assert.equal(result.failed.length, 0);
  assert.equal(result.others.length, 4);
});
