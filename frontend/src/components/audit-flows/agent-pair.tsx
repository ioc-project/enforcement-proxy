/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { ArrowRight } from "lucide-react";
import { Badge } from "@/components/ui/badge";

export function AgentPair({
  source,
  destination,
}: {
  source?: string;
  destination?: string;
}) {
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      <Badge
        variant="outline"
        className="max-w-full whitespace-normal break-all border-cyan-400/25 bg-cyan-400/5 text-xs text-cyan-100 normal-case"
      >
        {source || "Unknown source"}
      </Badge>
      <ArrowRight
        className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
        aria-hidden="true"
      />
      <Badge
        variant="outline"
        className="max-w-full whitespace-normal break-all border-violet-400/25 bg-violet-400/5 text-xs text-violet-100 normal-case"
      >
        {destination || "Unknown destination"}
      </Badge>
    </div>
  );
}
