// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Temporary exception authorized for PR #381 while private CFN/Vault access is
// repaired. Remove after that PR merges. Other PRs and merge groups stay strict.
const optional381 = new Set([
  'Go lint', 'Go test', 'Shared integration fixtures', 'Container build',
  'CFN audit, Envoy and SHADi integration',
  'Envoy ABI (linux/amd64)', 'Envoy ABI (linux/arm64)',
  ...['amd64', 'arm64'].flatMap(arch =>
    ['sidecar', 'wasm', 'shadi-verifier', 'operator', 'openshell-middleware', 'slim-mcp-host', 'mcp-ingress-guard']
      .map(image => `Container image (${image}, ${arch})`)),
]);

function evaluate(runs, context) {
  const exception = context.eventName === 'pull_request'
    && context.repo.owner === 'ioc-project' && context.repo.repo === 'enforcement-proxy'
    && context.payload.pull_request?.number === 381;
  const others = runs.filter(c => c.name !== 'ci-summary');
  const pending = others.filter(c => c.status !== 'completed');
  const unsuccessful = others.filter(c => c.status === 'completed'
    && !['success', 'neutral', 'skipped'].includes(c.conclusion));
  const isOptional = c => exception && c.conclusion === 'failure' && optional381.has(c.name);
  return { others, pending, optional: unsuccessful.filter(isOptional), failed: unsuccessful.filter(c => !isOptional(c)) };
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
    const result = evaluate(runs, context);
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
          ...result.others.map(c => [c.name, result.optional.includes(c)
            ? 'FAILURE — temporarily optional for PR #381' : c.conclusion]),
        ]).write();
      for (const c of result.optional) core.warning(`PR #381 temporary exception: ${c.name} failed`);
      core.info(`Evaluated ${result.others.length} checks; ${result.optional.length} explicitly optional failures.`);
      return;
    }
    core.info(`Waiting on: ${result.pending.map(c => c.name).join(', ')}`);
    await sleep(30000);
  }
}

module.exports = { evaluate, run };
