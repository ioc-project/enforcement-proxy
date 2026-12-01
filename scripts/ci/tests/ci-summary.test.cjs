// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { evaluate } = require('../ci-summary.cjs');

const context = { eventName: 'pull_request', repo: { owner: 'ioc-project', repo: 'enforcement-proxy' }, payload: { pull_request: { number: 381 } } };
const check = (name, conclusion, status = 'completed') => ({ name, conclusion, status });

test('failures remain blocking for every PR, including previously exempt jobs', () => {
  const runs = [check('Go test', 'failure')];
  assert.equal(evaluate(runs, context).failed.length, 1);
  const otherPR = { ...context, payload: { pull_request: { number: 382 } } };
  assert.equal(evaluate(runs, otherPR).failed.length, 1);
  assert.equal(evaluate(runs, { ...context, eventName: 'merge_group' }).failed.length, 1);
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

// These gates cover the native build and integration matrices through their
// aggregators, plus each independent validation job.
const requiredNames = [
  'Workflow and script checks', 'CLI package', 'Go lint', 'Go test', 'Proto checks',
  'Rust/Wasm test', 'SHADi Rust workspace', 'Container build',
  'Demo applications', 'Envoy ABI (linux/amd64)', 'Envoy ABI (linux/arm64)',
  'Helm deployment checks', 'Shared integration fixtures',
  'CFN audit, Envoy and SHADi integration',
];
const passing = () => requiredNames.map(name => check(name, 'success'));

test('skipped and neutral mandatory gates cannot approve a fork PR', () => {
  for (const name of requiredNames) {
    for (const conclusion of ['skipped', 'neutral']) {
      const runs = passing().map(c => c.name === name ? check(name, conclusion) : c);
      assert.deepEqual(evaluate(runs).failed.map(c => c.name), [name]);
    }
  }
});

test('missing mandatory checks are awaited, including an empty run', () => {
  assert.deepEqual(evaluate([]).missing, requiredNames);
  for (const name of requiredNames) {
    assert.deepEqual(evaluate(passing().filter(c => c.name !== name)).missing, [name]);
  }
});

test('all mandatory checks must succeed; optional publication and live CF may skip', () => {
  const result = evaluate([...passing(), check('Publish GHCR images and Helm chart', 'skipped'),
    check('Opt-in real CF contract smoke test', 'skipped'), check('optional check', 'neutral')]);
  assert.deepEqual(result.missing, []);
  assert.deepEqual(result.failed, []);
  assert.deepEqual(result.pending, []);
});
