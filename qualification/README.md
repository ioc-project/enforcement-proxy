<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Integration qualification

The [standalone applications](../demos/README.md) use the public CLI with an existing CF.
These [Docker](docker-compose/README.md) and [Minikube](mini-kube/README.md) fixtures
instead exercise managed platform setup, outages, UI verification and native runtime
contracts in isolated environments. Their test drivers can provision and tear down
infrastructure. Use only the documented test environments. Dated reports apply to the
specified revisions. Keep existing private state with its original checkout and paths.
