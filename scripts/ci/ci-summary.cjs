// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Keep these names aligned with the unconditional jobs in ci.yml. Matrix
// aggregators require success from every native build and integration suite.
const required = [
  'Workflow and script checks', 'CLI package', 'Go lint', 'Go test', 'Proto checks',
  'Rust/Wasm test', 'SHADi Rust workspace', 'Container build',
  'Demo applications', 'Envoy ABI (linux/amd64)', 'Envoy ABI (linux/arm64)',
  'Helm deployment checks', 'Shared integration fixtures',
  'CFN audit, Envoy and SHADi integration',
];

function evaluate(runs) {
  const others = runs.filter(c => c.name !== 'ci-summary');
  const pending = others.filter(c => c.status !== 'completed');
  const missing = required.filter(name => !others.some(c => c.name === name));
  const failed = others.filter(c => c.status === 'completed'
    && !(required.includes(c.name) ? ['success'] : ['success', 'neutral', 'skipped']).includes(c.conclusion));
  return { others, pending, failed, missing };
}

async function run({ github, context, core }) {
  const { owner, repo } = context.repo;
  const ref = context.payload.pull_request?.head.sha || context.sha;
  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
  // Match the org-admin aggregator's grace period for other workflows to start.
  await sleep(60000);
  for (;;) {
    const runs = await github.paginate(github.rest.checks.listForRef, {
      owner, repo, ref, per_page: 100, filter: 'latest',
    });
    const result = evaluate(runs);
    for (const c of result.others) {
      core.info(`${c.name}: ${c.status} / ${c.conclusion}`);
    }
    if (result.failed.length) {
      core.setFailed(`Failing checks: ${result.failed.map(c => c.name).join(', ')}`);
      return;
    }
    if (!result.pending.length && !result.missing.length) {
      await core.summary.addHeading('CI summary')
        .addTable([
          [{ data: 'Check', header: true }, { data: 'Result', header: true }],
          ...result.others.map(c => [c.name, c.conclusion]),
        ]).write();
      core.info(`All ${required.length} mandatory checks succeeded; evaluated ${result.others.length} checks in total.`);
      return;
    }
    core.info(`Waiting on: ${result.pending.map(c => c.name).join(', ')}`);
    // Jobs waiting for dependencies may not have a check run yet. Keep waiting
    // for them; the workflow timeout fails closed if a required job never starts.
    if (result.missing.length) core.info(`Required checks not yet reported: ${result.missing.join(', ')}`);
    await sleep(30000);
  }
}

module.exports = { evaluate, run };
