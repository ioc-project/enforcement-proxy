<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# CI execution blocks

`../../workflows/ci.yml` owns triggers, job/check names, runners, matrices, fork
restrictions, timeouts, permissions and the dependency graph. These local composite
actions hold execution steps only; they inherit the caller's environment and token
permissions. Vault inputs and matrix metadata are passed explicitly.

- `native-image`: architecture-native builds/tests, same-commit integration archives
  and qualified release exports.
- `envoy-abi`: actual platform ABI and trace bridge qualification.
- `integration-fixtures`: shared source-built protocol/POSIX fixtures and OpenShell
  HTTP receiver application.
- `integration-suite`: current-run image acquisition and required suites, including
  native OpenShell. Missing prerequisites or evidence fail the suite.
- `publish`: validate and publish qualified image archives and Helm, only after the
  caller's main-push condition and all gates pass.

`tooling` runs actionlint on both the workflow and synthetic, never-executed
workflows built from the composite bodies by `scripts/ci/lint-composite-actions.py`.
The aggregate integration check keeps its existing name for branch-rule stability;
its matrix now also requires OpenShell.

## Temporary private CFN pause

Private-CFN/Vault-dependent jobs are temporarily skipped for both pull requests
and main pushes. They run only when repository variable `PRIVATE_CFN_CI_ENABLED`
is explicitly set to `true`. The same gate applies to pull requests and main
pushes. No trigger or branch protection is changed.

The pause covers Go lint/tests, native image builds, Envoy ABI, integration
fixtures/suites, their aggregate gates, the opt-in real CF smoke test and
publication. Skipped qualification does not count as successful qualification
and cannot publish images. Workflow/script, protobuf, Rust/Wasm, SHADi Rust,
demo application, Helm and documentation checks remain enabled. `ci-summary`
continues to fail on actual failures and accepts skipped jobs.

After restoring and verifying private CFN/Vault access, resume with:

```sh
gh variable set PRIVATE_CFN_CI_ENABLED --body true --repo ioc-project/enforcement-proxy
```

An unset variable or a value other than `true` keeps the jobs skipped. Set it to
`false` to pause again. The existing fork, manual opt-in and publication gates
remain required when these jobs are enabled.
