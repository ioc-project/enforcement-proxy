# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Demo-owned inputs for installed CLI proxy enrollment and retirement."""
from pathlib import Path
import sys

DEMO = Path(__file__).resolve().parents[1]
sys.path.append(str(DEMO.parents[2] / 'scripts/lib'))
from kubernetes_demo_cli import KubernetesDemoCLI

runtime = KubernetesDemoCLI(
    DEMO=DEMO,
    NAME='noa-minikube',
    NAMESPACE='ioc-noa-demo',
    OPERATOR_NAMESPACE='ioc-noa-operator',
    SOURCE='noa-identities',
    RELEASE='noa',
)
