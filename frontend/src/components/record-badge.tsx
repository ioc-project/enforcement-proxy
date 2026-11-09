/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { Badge } from "@/components/ui/badge";
import { enumLabel } from "@/types/api/audit";

export function RecordBadge({ value }: { value?: string }) {
  const label = enumLabel(value).toLowerCase();
  const color =
    label === "block" || label === "blocked"
      ? "border-red-500/30 bg-red-500/5 text-red-300"
      : label === "allow" || label === "allowed"
        ? "border-emerald-500/30 bg-emerald-500/5 text-emerald-300"
        : label === "degraded" || label === "unsupported"
          ? "border-amber-500/30 bg-amber-500/5 text-amber-300"
          : "text-muted-foreground";
  return (
    <Badge variant="outline" className={color}>
      {label.replace(/\b\w/g, (letter) => letter.toUpperCase())}
    </Badge>
  );
}
