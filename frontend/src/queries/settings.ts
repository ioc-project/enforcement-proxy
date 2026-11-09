/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { settingsService } from "@/api/services/settings-api";
import { persistenceMode, type PersistenceMode } from "@/types/api/settings";

const settingsKey = ["settings"] as const;

export function useSettings() {
  return useQuery({
    queryKey: settingsKey,
    queryFn: async ({ signal }) => {
      const { data } = await settingsService.get({ signal });
      return persistenceMode(data.settings?.auditPersistenceMode).value;
    },
    retry: false,
    refetchOnWindowFocus: false,
  });
}

export function useUpdateSettings() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (mode: PersistenceMode) => {
      // Prevent an older read from replacing the update response in the cache.
      await client.cancelQueries({ queryKey: settingsKey });
      const { data } = await settingsService.update({
        auditPersistenceMode: mode,
      });
      return persistenceMode(data.settings?.auditPersistenceMode).value;
    },
    retry: false,
    onSuccess: (mode) => client.setQueryData(settingsKey, mode),
  });
}
