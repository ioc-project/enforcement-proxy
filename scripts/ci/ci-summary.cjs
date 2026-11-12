// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

function evaluate(runs) {
  const others = runs.filter(c => c.name !== 'ci-summary');
  const pending = others.filter(c => c.status !== 'completed');
  const failed = others.filter(c => c.status === 'completed'
    && !['success', 'neutral', 'skipped'].includes(c.conclusion));
  return { others, pending, failed };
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
    if (result.failed.length || !result.others.length) {
      core.setFailed(result.failed.length
        ? `Failing checks: ${result.failed.map(c => c.name).join(', ')}`
        : 'No other checks were found; refusing to report an empty CI run as passed.');
      return;
    }
    if (!result.pending.length) {
      await core.summary.addHeading('CI summary')
        .addTable([
          [{ data: 'Check', header: true }, { data: 'Result', header: true }],
          ...result.others.map(c => [c.name, c.conclusion]),
        ]).write();
      core.info(`Evaluated ${result.others.length} checks; all completed successfully, neutrally or skipped.`);
      return;
    }
    core.info(`Waiting on: ${result.pending.map(c => c.name).join(', ')}`);
    await sleep(30000);
  }
}

module.exports = { evaluate, run };
