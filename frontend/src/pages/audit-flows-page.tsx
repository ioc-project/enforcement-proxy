/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { FilterX, SlidersHorizontal } from "lucide-react";
import { toast } from "sonner";
import { ApiStateHandler } from "@/components/api-state-handler";
import { FlowOverviewCard } from "@/components/audit-flows/flow-overview-card";
import { FlowPagination } from "@/components/audit-flows/flow-pagination";
import { Card, CardContent } from "@/components/ui/card";
import { CardTableHeader } from "@/components/ui/card-table-header";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { useAuditFlows, useAuditFlowFilters } from "@/queries/audit-flows";
import { PATHS, auditFlowPath } from "@/router/paths";
import { enumLabel, formatCount } from "@/types/api/audit";
import { flowPage, flowPageSize } from "@/types/api/audit-flow";

export function AuditFlowsPage() {
  const [params, setParams] = useSearchParams();
  const [open, setOpen] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const search = params.get("search") ?? "";
  const [debounced, setDebounced] = useState(search);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(search), 300);
    return () => window.clearTimeout(timer);
  }, [search]);
  const selection = {
    search: debounced,
    sourceAgentId: params.get("source") ?? "",
    destinationAgentId: params.get("destination") ?? "",
    protocol: params.get("protocol") ?? "",
    masId: params.get("mas") ?? "",
    outcome: params.get("outcome") ?? "",
    disposition: params.get("disposition") ?? "",
  };
  const page = flowPage(params.get("page"));
  const pageSize = flowPageSize(params.get("page_size"));
  const flows = useAuditFlows(selection, page, pageSize);
  const filters = useAuditFlowFilters();
  const totals = useAuditFlowFilters(selection);
  const filterCount = Object.entries(selection).filter(
    ([key, value]) => key !== "search" && value,
  ).length;
  function update(key: string, value: string, replace = false) {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        if (value && value !== "all") next.set(key, value);
        else next.delete(key);
        if (key !== "page") next.delete("page");
        return next;
      },
      { replace },
    );
  }
  async function refresh() {
    setRefreshing(true);
    try {
      const results = await Promise.all([
        flows.refetch(),
        filters.refetch(),
        ...(filterCount || debounced ? [totals.refetch()] : []),
      ]);
      if (results.some((result) => result.isError))
        toast.error("Failed to refresh audit flows");
      else toast.success("Audit flows refreshed");
    } finally {
      setRefreshing(false);
    }
  }
  const controls = [
    {
      key: "source",
      label: "Source agent",
      options: filters.data?.sourceAgents,
    },
    {
      key: "destination",
      label: "Destination agent",
      options: filters.data?.destinationAgents,
    },
    { key: "protocol", label: "Protocol", options: filters.data?.protocols },
    { key: "mas", label: "MAS", options: filters.data?.masIds },
    {
      key: "outcome",
      label: "Applied outcome",
      options: filters.data?.outcomes,
    },
    {
      key: "disposition",
      label: "Returned disposition",
      options: filters.data?.dispositions,
    },
  ];
  const returnTo =
    PATHS.auditFlows + (params.size ? `?${params.toString()}` : "");
  return (
    <div className="space-y-6 capitalize">
      <div>
        <h1 className="text-2xl font-bold">Audit Flows</h1>
        <p className="text-muted-foreground">
          Explore related audit records grouped by correlation ID.
        </p>
      </div>
      <ApiStateHandler
        isLoading={flows.isPending}
        isError={flows.isError}
        error={flows.error}
        errorTitle="Audit flows unavailable"
        onRetry={() => void flows.refetch()}
        isRetrying={flows.isFetching}
      >
        <Card>
          <CardTableHeader
            title="Audit flows"
            description={
              totals.data
                ? `${formatCount(totals.data.totals?.flowCount)} flows · ${formatCount(totals.data.totals?.recordCount)} audit records`
                : "Related proxy operations and their enforcement outcomes"
            }
            refresh={{
              onRefresh: () => void refresh(),
              isLoading: refreshing,
              tooltip: "Refresh audit flows",
            }}
            search={{
              value: search,
              onChange: (value) => update("search", value, true),
              placeholder: "Search audit flows...",
            }}
            actions={
              <>
                <Button
                  variant="outline"
                  className="capitalize"
                  onClick={() => setOpen(true)}
                >
                  <SlidersHorizontal className="h-4 w-4" />
                  Other filters{" "}
                  {filterCount > 0 && (
                    <Badge variant="secondary">{filterCount}</Badge>
                  )}
                </Button>
                {(filterCount > 0 || search) && (
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label="Clear filters"
                    onClick={() => setParams(new URLSearchParams())}
                  >
                    <FilterX className="h-4 w-4" />
                  </Button>
                )}
              </>
            }
          />
          <CardContent className="space-y-4 px-6 pt-4">
            <ApiStateHandler
              isEmpty={!flows.data?.flows.length}
              emptyMessage="No audit flows match these filters."
            >
              <div className="space-y-3">
                {flows.data?.flows.map((flow) => (
                  <FlowOverviewCard
                    key={flow.traceId}
                    summary={flow}
                    detailTo={`${auditFlowPath(flow.traceId!)}?${new URLSearchParams({ return_to: returnTo })}`}
                  />
                ))}
              </div>
            </ApiStateHandler>
            {flows.data && !flows.isError && (
              <FlowPagination
                page={page}
                pageSize={pageSize}
                total={flows.data.total}
                subject="flows"
                onPageChange={(value) =>
                  update("page", value > 1 ? String(value) : "")
                }
                onPageSizeChange={(value) =>
                  update("page_size", value === 5 ? "" : String(value))
                }
              />
            )}
          </CardContent>
        </Card>
      </ApiStateHandler>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent
          side="right"
          className="w-[min(440px,95vw)] capitalize sm:max-w-[440px]"
        >
          <SheetHeader className="border-b px-5 py-4">
            <SheetTitle>Other filters</SheetTitle>
            <SheetDescription>
              Match related records while keeping the full flow visible.
            </SheetDescription>
          </SheetHeader>
          <div className="flex-1 overflow-y-auto px-5 py-4">
            <ApiStateHandler
              isLoading={filters.isPending}
              isError={filters.isError}
              error={filters.error}
              onRetry={() => void filters.refetch()}
              isRetrying={filters.isFetching}
            >
              <div className="space-y-4">
                {controls.map((control) => (
                  <div key={control.key} className="space-y-2">
                    <label
                      className="block text-sm"
                      htmlFor={`flow-${control.key}`}
                    >
                      {control.label}
                    </label>
                    <Select
                      value={params.get(control.key) || "all"}
                      onValueChange={(value) => update(control.key, value)}
                    >
                      <SelectTrigger
                        id={`flow-${control.key}`}
                        className="w-full"
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent className="capitalize">
                        <SelectItem value="all">All</SelectItem>
                        {control.options?.map((option) => (
                          <SelectItem
                            key={option.value}
                            value={option.value || "unspecified"}
                          >
                            <span
                              className={
                                control.key === "mas" ||
                                control.key === "source" ||
                                control.key === "destination"
                                  ? "normal-case"
                                  : ""
                              }
                            >
                              {control.key === "outcome" ||
                              control.key === "disposition"
                                ? enumLabel(option.value || "Unspecified")
                                : option.value}
                            </span>
                            <span className="ml-2 text-muted-foreground">
                              ({formatCount(option.count)} flows)
                            </span>
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                ))}
              </div>
            </ApiStateHandler>
          </div>
          <div className="border-t px-5 py-4">
            <Button
              type="button"
              variant="outline"
              className="w-full gap-1.5"
              disabled={filterCount === 0}
              onClick={() => setParams(new URLSearchParams())}
            >
              <FilterX className="h-4 w-4" />
              Clear filters
            </Button>
          </div>
        </SheetContent>
      </Sheet>
    </div>
  );
}
