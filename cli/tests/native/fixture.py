# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Ephemeral native installation with app facts and package-owned setup only."""
import atexit
from pathlib import Path
import shutil
import sys
import tempfile
from ioc_scaling.resources import ASSETS

_temp = tempfile.TemporaryDirectory(prefix='ioc-native-tests-')
atexit.register(_temp.cleanup)
ROOT = Path(_temp.name).resolve()
source = Path(__file__).resolve().parents[1] / 'fixtures/noa-source'
shutil.copytree(source, ROOT, dirs_exist_ok=True)
shutil.copytree(ASSETS / 'noa', ROOT, dirs_exist_ok=True)
shutil.copytree(ASSETS / 'proxy', ROOT, dirs_exist_ok=True)
(ROOT / 'Makefile').write_text('demo:\n\tIOC_SETUP_SOURCE_ROOT=$(CURDIR) DEMO_CFN_DEPLOYMENT_ROOT=$${DEMO_CFN_DEPLOYMENT_ROOT:-$(CURDIR)/platform} DEMO_IMAGES=$(images) PYTHON='+sys.executable+' bash scripts/demos/demo.sh noa $(action) $(adapter) $(infra)\n')

import sys
sys.path.insert(0, str(ROOT))
