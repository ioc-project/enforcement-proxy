/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { V1AuditPersistenceMode as Mode } from "@/api/generated/proxy/settings_service.api";

export const persistenceModes = [
  {
    value: Mode.AUDIT_PERSISTENCE_MODE_INTERNAL,
    label: "Internal database",
    description:
      "New audit records are stored in the proxy's internal database.",
    usesInternal: true,
    usesCfn: false,
  },
  {
    value: Mode.AUDIT_PERSISTENCE_MODE_CFN,
    label: "CFN",
    description:
      "Internal storage is disabled. CFN is selected for new audit records.",
    usesInternal: false,
    usesCfn: true,
  },
  {
    value: Mode.AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN,
    label: "Internal database and CFN",
    description: "Internal storage and CFN are selected for new audit records.",
    usesInternal: true,
    usesCfn: true,
  },
  {
    value: Mode.AUDIT_PERSISTENCE_MODE_NONE,
    label: "None",
    description: "New audit records are not stored in either destination.",
    usesInternal: false,
    usesCfn: false,
  },
] as const;

export type PersistenceMode = (typeof persistenceModes)[number]["value"];

export function persistenceMode(value: unknown) {
  const mode = persistenceModes.find((option) => option.value === value);
  if (!mode)
    throw new Error(
      "The backend returned an unsupported audit persistence mode.",
    );
  return mode;
}
