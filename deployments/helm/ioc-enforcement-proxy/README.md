<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# IoC Enforcement Proxy Helm installation

The [setup CLI](../../../cli/README.md) bundles a versioned copy of this chart
and combines owner values with canonical identities. This guide covers the native
chart contract; a separately managed CF/OXP stack and CE can also be selected
through the CLI. Neither path deploys your application workloads for you.

This chart deploys the installation controller. The controller owns complete per-MAS Envoy/Istio
or SHADi configuration, plus an opt-in experimental native OpenShell adapter,
from protected canonical identities and supported application settings.
CFN, its database, OXP and Istio are external. No proxy database, audit service, BFF or frontend
is deployed.

Set `operator.installationID`, explicitly select `operator.workloadNamespaces`, and supply
`operator.runtime.CF_ENFORCEMENT_*` connection settings. Direct CFN audit uses the same connection,
with `AUDIT_QUEUE_CAPACITY` and `AUDIT_RPC_TIMEOUT` bounding its volatile queue. Audit delivery
is best effort and does not gate workload activation. `AuditCFNReachable` reports Envoy's
observed availability separately; SHADi and OpenShell report `Unknown` after qualification
because their controllers do not probe CFN audit reachability. See the
[audit contract](../../../docs/specs/audit-persistence-settings.md).

Envoy additionally requires a qualified `operator.release.bundleConfigMap` and existing
`operator.istio.telemetryProvider`; native SHADi does not. For SHADi, supply qualified immutable
`SHADI_HOST_IMAGE`, `SHADI_MCP_HOST_IMAGE` and `SHADI_VERIFIER_IMAGE` references in
`operator.runtime`. Empty or mutable image inputs keep SHADi bindings inactive.
OpenShell additionally requires `openshell.enabled`, explicit CNI qualification
and an installed official Agent Sandbox controller/CRDs. Supply digest-pinned
`OPENSHELL_CLIENT_IMAGE` and `OPENSHELL_MIDDLEWARE_IMAGE`; official gateway,
supervisor and sandbox defaults are pinned to v0.1.6. Its fixed gateway accounts
receive the official driver's limited cluster reads/TokenReview grant and
namespaced sandbox writes. See [the native setup contract](operator.md#experimental-native-openshell).

Merge [automatic identity values](examples/automatic-identities.values.yaml) with installation
values. Each entry creates a protected labelled ConfigMap with `namespace`, `adapter` and literal
`identity` YAML/JSON. IDs are supplied once, workspace is `default`, and workload references are exact.
A dedicated ServiceAccount protects each binding API. There are no handwritten route lists or journal credentials.

The controller does not validate CFN membership. It stages generations, revokes stale admissions
and qualifies physical bindings before granting a bounded activation lease. Protected controller
configuration, signers and activation state remain installation-owned. See the [operator guide](operator.md).

## Component names

The optional node guard has one cluster owner: a persistent claim in
`kube-system/ioc-node-guard-owner` and per-node ownership files. Other releases
cannot install conflicting guard configurations. Its immutable versioned ConfigMap
requires a `cluster-v1` compatible installer image. Before migrating from or rolling
back to a legacy installer, drain all protected workloads and installer Pods on all
nodes and explicitly retire their entries/credentials. Helm upgrade checks labelled
legacy DaemonSets/Pods using cluster-wide reads; offline rendering and rollback do
not run that check. Never release the cluster claim until every node is retired.
See the [node guard migration contract](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/node-guard/README.md#legacy-migration-and-explicit-retirement).

Default controller name is `ioc-enforcement-proxy-operator`; `fullnameOverride` selects its prefix.
Long prefixes are shortened for valid RBAC names. Keep a stable installation identity and namespace
on upgrades. Existing audit volumes from earlier releases require owner-managed retirement;
this chart does not migrate or delete stored data.

Rendering establishes packaging compatibility. Live CF/CE, production TLS and receipt/readback
qualification require separate deployment evidence. The pinned CFN audit contract now includes
OpenShell variants. Named local native campaigns provide scoped evidence; `hck.2` retains
release-profile audit qualification with the supported production CFN/CE and transport.

Custom CF trust/client file references are loaded inside the adapter. They must refer to files
readable in that workload. The generated SHADi Deployment and reusable Docker recipe do not
provide a dedicated CF credential projection input; setting host file paths alone does not
provision those files. Envoy preserves supported owner-mounted CF credentials. Default TLS
uses system trust; production custom-credential packaging requires separate qualification.
