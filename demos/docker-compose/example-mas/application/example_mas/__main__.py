# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import uvicorn
from .app import create_app

uvicorn.run(create_app(), host="0.0.0.0", port=8000)
