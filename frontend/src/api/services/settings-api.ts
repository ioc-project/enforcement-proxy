/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import * as Client from "@/api/generated/proxy/settings_service.api";
import { API_BASE_URL, apiError } from "@/lib/api";

const api = new Client.Api<unknown>({ baseURL: API_BASE_URL });
api.instance.interceptors.response.use(
  (response) => response,
  (error) => Promise.reject(apiError(error)),
);

export const settingsService = {
  get: api.v1.settingsServiceGetSettings,
  update: api.v1.settingsServiceUpdateSettings,
};
