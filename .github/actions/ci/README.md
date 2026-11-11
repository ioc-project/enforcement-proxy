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
