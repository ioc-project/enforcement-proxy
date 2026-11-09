# 0047 — OpenShell attaches existing canonical identities without a bootstrap receipt

**Status:** Accepted — 2026-11-09, at Rafael's explicit request.

**Amends:** [0044](0044-automatic-adapter-discovery-and-continuous-reconciliation.md)'s
Docker identity/reconciliation contract for the OpenShell adapter selected by
[0045](0045-december-releases-sidecar-and-openshell-shadi-follows.md). Does not change release
coverage, the Proposed LLM amendment or live qualification gates.

## Context

The OpenShell adapter already binds canonical IDs to authenticated sandbox context. The Docker
NOA launcher nevertheless required the bootstrap provisioning receipt and rejected external
attachment. Its generated identity file was a one-time projection, so the controller could not
observe later edits to the original YAML. Attachment also shared the owned CE output directory.

## Decision

Accept the same complete canonical YAML used by Envoy and SHADi for `bootstrap=no`, `register-ce`
and `attach`. Require default workspace and explicit MAS, member, MCP and provider identities.
Preserve those IDs across adapter switches; their existence and CFN membership remain the owner's
responsibility. Never query CFN for ID resolution or join names/URLs to identities.

The controller watches the canonical source directly. A generated internal mapping explicitly
projects scoped workload references to native references, including omission of the browser
caller. It carries no canonical IDs or route tables. Bind each remaining reference to the native
UUID returned by authenticated OpenShell creation and verified inventory. Keep canonical IDs,
workload references, sandbox UUIDs and activity references separate.

External attachment has no provisioning receipt. It retains all native resource ownership,
authentication, isolation, policy, activation and retirement checks. Owned bootstrap input still
requires its complete receipt and matching identity/MAS hashes. Render external CE inputs in a
separate directory and refuse to overwrite an owned provisioning directory.

Use the entire canonical revision for reconciliation. Revoke old generations on input or physical
instance changes; activate only after fresh UUID/policy/readiness qualification and rereading
the desired source. Unavailable or invalid input, changed trust or incomplete observations remain
fail closed. No legacy frozen projection fallback is added.

## Consequences and evidence

Local tests cover both provisioning modes, invalid inputs before mutation, three-adapter identity
continuity, receipt preservation, YAML updates and native recreation/fencing. They do not establish
a successful campaign against real CF/CE/OXP. Both bootstrap modes, all three adapter transitions,
updated YAML and recreated sandboxes still require named live runs with independent effects,
expected audit evidence and old-generation denial. Prior OpenShell qualification does not qualify
this new external onboarding path.

The [setup specification](../specs/adapter-setup.md#contract-for-the-demos-reorganization-migration)
owns the coordinated migration contract for `ioc-scaling-demos`; that repository is unchanged.
