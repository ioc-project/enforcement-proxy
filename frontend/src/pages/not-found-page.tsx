/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import {
  ArrowUpRight,
  FileQuestion,
  LayoutDashboard,
  Logs,
  Workflow,
} from "lucide-react";
import { Link, useLocation } from "react-router-dom";
import { Card, CardContent } from "@/components/ui/card";
import { PATHS } from "@/router/paths";

const recoveryLinks = [
  {
    to: PATHS.dashboard,
    label: "Dashboard",
    description: "View persisted record totals and applied outcomes.",
    icon: LayoutDashboard,
  },
  {
    to: PATHS.auditFlows,
    label: "Audit flows",
    description: "Explore grouped operations and agent connections.",
    icon: Workflow,
  },
  {
    to: PATHS.auditRecords,
    label: "Audit records",
    description: "Inspect individual operations and retained evidence.",
    icon: Logs,
  },
];

export function NotFoundPage() {
  const location = useLocation();
  return (
    <div className="mx-auto flex min-h-[calc(100vh-11rem)] w-full max-w-5xl flex-col justify-center gap-6 py-10 capitalize">
      <div className="max-w-2xl">
        <div className="mb-4 flex size-11 items-center justify-center rounded-lg border border-cyan-500/25 bg-cyan-500/10 text-cyan-200">
          <FileQuestion className="size-5" aria-hidden="true" />
        </div>
        <p className="font-mono text-xs tracking-widest text-muted-foreground">
          404 / Route not found
        </p>
        <h1 className="mt-2 text-3xl font-bold tracking-tight">
          Route not found
        </h1>
        <p className="mt-3 max-w-xl text-sm text-muted-foreground">
          This path does not match an IoC Enforcement Proxy page. Check the
          address or choose a page below.
        </p>
        <code className="mt-4 block max-w-full break-all rounded-md border bg-muted/20 px-3 py-2 font-mono text-xs leading-5 text-cyan-300/80 normal-case">
          {location.pathname}
        </code>
      </div>
      <nav aria-label="Recovery pages" className="grid gap-3 md:grid-cols-3">
        {recoveryLinks.map(({ to, label, description, icon: Icon }) => (
          <Link
            key={to}
            to={to}
            className="group rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
          >
            <Card className="h-full gap-0 py-0 transition-colors group-hover:border-cyan-500/30 group-hover:bg-muted/15">
              <CardContent className="flex h-full items-start gap-3 p-4">
                <div className="flex size-9 shrink-0 items-center justify-center rounded-md border bg-muted/20 text-muted-foreground transition-colors group-hover:text-cyan-300">
                  <Icon className="size-4" aria-hidden="true" />
                </div>
                <div className="min-w-0 flex-1">
                  <p className="text-sm font-semibold">{label}</p>
                  <p className="mt-1 text-xs leading-5 text-muted-foreground">
                    {description}
                  </p>
                </div>
                <ArrowUpRight
                  className="size-4 shrink-0 text-muted-foreground/50 transition-colors group-hover:text-cyan-300"
                  aria-hidden="true"
                />
              </CardContent>
            </Card>
          </Link>
        ))}
      </nav>
    </div>
  );
}
