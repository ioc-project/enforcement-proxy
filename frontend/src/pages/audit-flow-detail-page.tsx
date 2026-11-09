/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { Link, useLocation, useSearchParams } from "react-router-dom";
import { ChevronRight, Home, Logs, Workflow, RefreshCw } from "lucide-react";
import { toast } from "sonner";
import { ApiStateHandler } from "@/components/api-state-handler";
import { FlowOverviewCard } from "@/components/audit-flows/flow-overview-card";
import { FlowRecordsExplorer } from "@/components/audit-flows/flow-records-explorer";
import { lazy, Suspense } from "react";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { useQueryClient } from "@tanstack/react-query";
import { useAuditFlowDetail } from "@/queries/audit-flows";
import { PATHS, auditFlowIdFromPath } from "@/router/paths";
import { flowPage, flowPageSize } from "@/types/api/audit-flow";
import { formatCount } from "@/types/api/audit";

const FlowGraph = lazy(() =>
  import("@/components/audit-flows/flow-graph").then((module) => ({
    default: module.FlowGraph,
  })),
);

export function AuditFlowDetailPage() {
  const location = useLocation();
  const traceId = auditFlowIdFromPath(location.pathname);
  const [params, setParams] = useSearchParams();
  const client = useQueryClient();
  const query = useAuditFlowDetail(traceId);
  const view = params.get("view") === "graph" ? "graph" : "records";
  const backParam = params.get("return_to");
  const backTo =
    backParam === PATHS.auditFlows ||
    backParam?.startsWith(`${PATHS.auditFlows}?`)
      ? backParam
      : PATHS.auditFlows;
  const notFound =
    (query.error as (Error & { status?: number }) | null)?.status === 404;
  function update(updates: Record<string, string | null>) {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        Object.entries(updates).forEach(([key, value]) => {
          if (value) next.set(key, value);
          else next.delete(key);
        });
        return next;
      },
      { replace: true },
    );
  }
  async function refresh() {
    const result = await query.refetch();
    await Promise.all([
      client.invalidateQueries({ queryKey: ["audit-flow-records", traceId] }),
      client.invalidateQueries({ queryKey: ["audit-record"] }),
    ]);
    if (result.isError) toast.error("Failed to refresh audit flow");
    else toast.success("Audit flow refreshed");
  }
  return (
    <div className="space-y-6 capitalize">
      <nav className="flex items-center gap-1 text-sm" aria-label="Breadcrumb">
        <Link
          to={PATHS.dashboard}
          aria-label="Dashboard"
          className="text-muted-foreground hover:text-foreground"
        >
          <Home className="h-3.5 w-3.5" />
        </Link>
        <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/50" />
        <Link
          to={backTo}
          className="text-muted-foreground hover:text-foreground"
        >
          Audit flows
        </Link>
        <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/50" />
        <span className="font-medium" aria-current="page">
          Details
        </span>
      </nav>
      <div className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
        <div className="min-w-0">
          <h1 className="text-2xl font-bold">Audit Flow Details</h1>
          <p className="text-muted-foreground">
            Review related proxy operations, enforcement outcomes, and agent
            flow.
          </p>
          <code className="mt-1 block break-all text-xs text-cyan-300/75 normal-case">
            Trace ID {traceId}
          </code>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                aria-label="Refresh audit flow"
                disabled={query.isFetching}
                onClick={() => void refresh()}
              >
                <RefreshCw
                  className={
                    query.isFetching ? "h-4 w-4 animate-spin" : "h-4 w-4"
                  }
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent>Refresh audit flow</TooltipContent>
          </Tooltip>
        </div>
      </div>
      {notFound ? (
        <div className="rounded-lg border p-10 text-center">
          <h2 className="text-xl font-semibold">Audit flow not found</h2>
          <p className="mt-2 text-sm text-muted-foreground">
            No persisted audit records have this correlation ID.
          </p>
        </div>
      ) : (
        <ApiStateHandler
          isLoading={query.isPending}
          isError={query.isError}
          error={query.error}
          errorTitle="Audit flow unavailable"
          onRetry={() => void query.refetch()}
          isRetrying={query.isFetching}
        >
          {query.data?.summary && (
            <div className="space-y-6">
              <FlowOverviewCard summary={query.data.summary} />
              <Tabs
                value={view}
                onValueChange={(value) => update({ view: value })}
                className="space-y-4"
              >
                <TabsList variant="underline">
                  <TabsTrigger value="records" className="capitalize">
                    <Logs className="h-4 w-4" />
                    Audit records
                    <span className="rounded-md bg-muted px-1.5 py-0.5 text-[10px] tabular-nums text-muted-foreground">
                      {formatCount(query.data.summary.recordCount)}
                    </span>
                  </TabsTrigger>
                  <TabsTrigger value="graph" className="capitalize">
                    <Workflow className="h-4 w-4" />
                    Agent flow
                  </TabsTrigger>
                </TabsList>
                <TabsContent value="records">
                  <FlowRecordsExplorer
                    id={traceId!}
                    page={flowPage(params.get("records_page"))}
                    pageSize={flowPageSize(params.get("records_page_size"), 10)}
                    selected={params.get("record") ?? ""}
                    onSelect={(id) => update({ record: id, record_tab: null })}
                    onPage={(page) =>
                      update({
                        records_page: page > 1 ? String(page) : null,
                        record: null,
                        record_tab: null,
                      })
                    }
                    onPageSize={(size) =>
                      update({
                        records_page_size: size === 10 ? null : String(size),
                        records_page: null,
                        record: null,
                        record_tab: null,
                      })
                    }
                    returnTo={location.pathname + location.search}
                  />
                </TabsContent>
                <TabsContent value="graph">
                  <Suspense
                    fallback={
                      <div className="rounded-lg border p-10 text-center text-sm text-muted-foreground">
                        Loading agent flow...
                      </div>
                    }
                  >
                    <FlowGraph connections={query.data.connections ?? []} />
                  </Suspense>
                </TabsContent>
              </Tabs>
            </div>
          )}
        </ApiStateHandler>
      )}
    </div>
  );
}
