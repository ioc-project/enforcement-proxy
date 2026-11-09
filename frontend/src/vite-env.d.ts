/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

/// <reference types="vite/client" />

// Optional deployment-time override, loaded before the application bundle.
interface IocEnforcementRuntimeConfig {
  apiBaseUrl?: string;
}

interface Window {
  __IOC_ENFORCEMENT_CONFIG__?: IocEnforcementRuntimeConfig;
}
