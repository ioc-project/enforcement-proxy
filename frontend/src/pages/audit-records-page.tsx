/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useEffect, useMemo, useRef, useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { ArrowRight, FilterX, Logs, SlidersHorizontal } from "lucide-react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { ApiStateHandler } from "@/components/api-state-handler";
import { RecordBadge } from "@/components/record-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { DataTable } from "@/components/ui/data-table";
import { CardTableHeader } from "@/components/ui/card-table-header";
import { DateHover } from "@/components/ui/date-hover";
import { Input } from "@/components/ui/input";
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
import { useAuditFilters, useAuditRecords } from "@/queries/audit";
import { auditRecordPath } from "@/router/paths";
import {
  observationLabel,
  isObservation,
  isResponseObservation,
  middlewareTarget,
  middlewareSummary,
  hasAppliedOutcome,
  type AuditRecord,
} from "@/types/api/audit";

const PAGE_SIZE = 10;
const PAGE_SIZE_OPTIONS = [10, 20, 30, 40, 50];
const values = (items?: { value?: string }[]) =>
  items?.map((item) => item.value || "").filter(Boolean) ?? [];

export function AuditRecordsPage() {
  const [params, setParams] = useSearchParams();
  const pendingParams = useRef(params);
  useEffect(() => {
    pendingParams.current = params;
  }, [params]);
  const writeParams = (next: URLSearchParams, replace = false) => {
    // Router navigation is asynchronous; a second edit must include the first
    // even if its render has not committed yet.
    pendingParams.current = next;
    setParams(next, { replace });
  };
  const navigate = useNavigate();
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const page = Math.max(1, Number(params.get("page")) || 1);
  const pageSizeValue = Number(params.get("page_size"));
  const pageSize = PAGE_SIZE_OPTIONS.includes(pageSizeValue)
    ? pageSizeValue
    : PAGE_SIZE;
  const searchParam = params.get("search") ?? "";
  const [debouncedSearch, setDebouncedSearch] = useState(searchParam);
  useEffect(() => {
    const timeout = window.setTimeout(
      () => setDebouncedSearch(searchParam),
      300,
    );
    return () => window.clearTimeout(timeout);
  }, [searchParam]);
  const query = {
    page,
    pageSize,
    search: debouncedSearch || undefined,
    traceId: params.get("trace_id") || undefined,
    spanId: params.get("span_id") || undefined,
    authorizationRecordId: params.get("authorization_record_id") || undefined,
    sourceAgentId: params.get("source") || undefined,
    destinationAgentId: params.get("destination") || undefined,
    disposition: params.get("disposition") || undefined,
    outcome: params.get("outcome") || undefined,
  };
  const records = useAuditRecords(query);
  const filters = useAuditFilters();
  const hasSecondaryFilters = Boolean(
    query.traceId ||
    query.spanId ||
    query.authorizationRecordId ||
    query.sourceAgentId ||
    query.destinationAgentId ||
    query.disposition ||
    query.outcome,
  );
  const filterCount = [
    query.traceId,
    query.spanId,
    query.authorizationRecordId,
    query.sourceAgentId,
    query.destinationAgentId,
    query.disposition,
    query.outcome,
  ].filter(Boolean).length;
  const hasActiveFilters = hasSecondaryFilters || Boolean(query.search);
  const hasRecordsOnOtherPages = (records.data?.total ?? 0) > 0;
  const update = (key: string, value: string, replace = false) => {
    const next = new URLSearchParams(pendingParams.current);
    if (value && value !== "all") next.set(key, value);
    else next.delete(key);
    next.delete("page");
    writeParams(next, replace);
  };
  const clearFilters = () => writeParams(new URLSearchParams());
  const goToPage = (nextPage: number) => {
    const next = new URLSearchParams(pendingParams.current);
    if (nextPage > 1) next.set("page", String(nextPage));
    else next.delete("page");
    writeParams(next);
  };
  const setPageSize = (nextPageSize: number) => {
    const next = new URLSearchParams(pendingParams.current);
    if (nextPageSize === PAGE_SIZE) next.delete("page_size");
    else next.set("page_size", String(nextPageSize));
    next.delete("page");
    writeParams(next);
  };
  const handleRefresh = async () => {
    setIsRefreshing(true);
    try {
      const result = await records.refetch();
      if (result.error) toast.error("Failed to refresh audit records");
      else toast.success("Audit records refreshed");
    } catch {
      toast.error("Failed to refresh audit records");
    } finally {
      setIsRefreshing(false);
    }
  };
  const returnTo =
    "/audit-records" + (params.size ? "?" + params.toString() : "");
  const columns = useMemo<ColumnDef<AuditRecord>[]>(
    () => [
      {
        id: "recordedAt",
        header: "Recorded",
        cell: ({ row }) => (
          <DateHover
            date={row.original.recordedAt}
            className="text-muted-foreground"
          />
        ),
      },
      {
        id: "agents",
        header: "Source → destination",
        cell: ({ row }) => {
          const source = row.original.sourceAgentId || "—";
          const destination = row.original.destinationAgentId || "—";
          return (
            <div
              className="flex min-w-[240px] items-center justify-center gap-1.5"
              title={`${source} → ${destination}`}
            >
              <Badge
                variant="outline"
                className="whitespace-normal break-all border-cyan-500/30 px-2 py-0.5 font-mono text-xs text-cyan-200 lowercase"
              >
                {source}
              </Badge>
              <ArrowRight
                aria-hidden="true"
                className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
              />
              <Badge
                variant="outline"
                className="whitespace-normal break-all border-violet-500/30 px-2 py-0.5 font-mono text-xs text-violet-200 lowercase"
              >
                {destination}
              </Badge>
            </div>
          );
        },
      },
      {
        id: "protocol",
        header: "Protocol / route",
        cell: ({ row }) => (
          <div className="flex min-w-[180px] items-center justify-center gap-2">
            <Badge
              variant="outline"
              className="shrink-0 px-1.5 py-0 font-mono text-[10px] lowercase"
              title={row.original.protocol}
            >
              {row.original.protocol || "—"}
            </Badge>
            <span
              className="min-w-0 truncate font-mono text-xs text-muted-foreground lowercase"
              title={row.original.route}
            >
              {row.original.route || "—"}
            </span>
          </div>
        ),
      },
      {
        id: "observation",
        header: "Observation",
        cell: ({ row }) => (
          <div className="min-w-0 space-y-1 text-xs">
            <span>{observationLabel(row.original)}</span>
            {middlewareTarget(row.original) && (
              <p className="max-w-64 break-all font-mono normal-case">
                {middlewareTarget(row.original)}
              </p>
            )}
            {middlewareSummary(row.original) && (
              <p className="text-muted-foreground normal-case">
                {middlewareSummary(row.original)}
              </p>
            )}
          </div>
        ),
      },
      {
        id: "disposition",
        header: "CF disposition",
        cell: ({ row }) =>
          isResponseObservation(row.original) ? (
            <span className="text-xs text-muted-foreground">
              Not a decision
            </span>
          ) : (
            <RecordBadge value={row.original.returnedDisposition} />
          ),
      },
      {
        id: "outcome",
        header: "Outcome",
        cell: ({ row }) =>
          isObservation(row.original) && !hasAppliedOutcome(row.original) ? (
            <span className="text-xs text-muted-foreground">
              Execution not observed
            </span>
          ) : (
            <RecordBadge value={row.original.appliedOutcome} />
          ),
      },
    ],
    [],
  );
  return (
    <div className="space-y-6 capitalize">
      <div>
        <h1 className="text-2xl font-bold">Audit records</h1>
        <p className="text-muted-foreground">
          Browse persisted evidence and open a record for all available detail.
        </p>
      </div>
      <ApiStateHandler
        isLoading={records.isPending}
        isError={records.isError}
        error={records.error}
        errorTitle="Audit records unavailable"
        onRetry={() => void records.refetch()}
        isRetrying={records.isFetching}
      >
        <Card>
          <CardTableHeader
            title="Audit records"
            description={
              records.data
                ? `${records.data.total} audit records`
                : "Persisted proxy operations and their enforcement outcomes"
            }
            refresh={{
              onRefresh: () => void handleRefresh(),
              isLoading: isRefreshing,
              tooltip: "Refresh audit records",
            }}
            search={{
              value: searchParam,
              onChange: (value) => update("search", value, true),
              placeholder: "Search audit records...",
            }}
            actions={
              <>
                <Button
                  type="button"
                  variant="outline"
                  aria-pressed={hasSecondaryFilters}
                  className="capitalize"
                  onClick={() => setFiltersOpen(true)}
                >
                  <SlidersHorizontal className="h-4 w-4" />
                  Other filters
                  {filterCount > 0 && (
                    <Badge variant="secondary">{filterCount}</Badge>
                  )}
                </Button>
                {(hasSecondaryFilters || searchParam) && (
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label="Clear filters"
                    onClick={clearFilters}
                  >
                    <FilterX className="h-4 w-4" />
                  </Button>
                )}
              </>
            }
          />
          <CardContent className="space-y-4 px-6 pt-4">
            <DataTable
              columns={columns}
              data={records.data?.records ?? []}
              hideSearch
              tableClassName="[&_th]:text-center [&_td]:py-3 [&_td]:text-center"
              paginationClassName="px-0"
              serverPage={page}
              serverPageSize={pageSize}
              serverPageCount={Math.max(
                1,
                Math.ceil((records.data?.total ?? 0) / pageSize),
              )}
              serverTotal={records.data?.total ?? 0}
              onServerPageChange={goToPage}
              onServerPageSizeChange={setPageSize}
              onRowClick={(record) =>
                navigate(auditRecordPath(record.auditRecordId || ""), {
                  state: { returnTo },
                })
              }
              getRowId={(record) => record.auditRecordId || ""}
              emptyState={
                <div className="flex flex-col items-center justify-center gap-3 py-10 text-muted-foreground">
                  <Logs className="h-8 w-8 opacity-40" aria-hidden="true" />
                  <div className="space-y-1 text-center">
                    <p className="text-sm font-medium text-foreground">
                      {hasRecordsOnOtherPages
                        ? "No audit records on this page"
                        : hasActiveFilters
                          ? "No audit records match these filters."
                          : "No audit records yet"}
                    </p>
                    <p className="text-xs">
                      {hasRecordsOnOtherPages
                        ? "Choose another page to view existing records."
                        : hasActiveFilters
                          ? "Try adjusting the search or filters."
                          : "Audit records will appear here once persisted by the controller."}
                    </p>
                  </div>
                </div>
              }
            />
          </CardContent>
        </Card>
      </ApiStateHandler>
      <Sheet open={filtersOpen} onOpenChange={setFiltersOpen}>
        <SheetContent
          side="right"
          className="w-[min(440px,95vw)] capitalize sm:max-w-[440px]"
        >
          <SheetHeader className="border-b px-5 py-4">
            <SheetTitle>Other filters</SheetTitle>
            <SheetDescription>
              Narrow audit records by activity, agent, disposition, and outcome.
            </SheetDescription>
          </SheetHeader>
          <div className="flex-1 overflow-y-auto px-5 py-4">
            {filters.isError && (
              <p role="alert" className="mb-4 text-xs text-amber-300">
                Filter options are unavailable; the record list is still usable.
              </p>
            )}
            <div className="space-y-4">
              <label className="block space-y-2 text-sm">
                <span>Trace ID</span>
                <Input
                  aria-label="Trace ID"
                  value={query.traceId ?? ""}
                  placeholder="Exact trace ID"
                  onChange={(event) =>
                    update("trace_id", event.target.value, true)
                  }
                />
              </label>
              <label className="block space-y-2 text-sm">
                <span>Activity span ID</span>
                <Input
                  aria-label="Activity span ID"
                  value={query.spanId ?? ""}
                  placeholder="Exact span ID"
                  onChange={(event) =>
                    update("span_id", event.target.value, true)
                  }
                />
              </label>
              <FilterSelect
                label="Source agent"
                value={query.sourceAgentId}
                options={values(filters.data?.sourceAgents)}
                onChange={(value) => update("source", value)}
              />
              <FilterSelect
                label="Destination agent"
                value={query.destinationAgentId}
                options={values(filters.data?.destinationAgents)}
                onChange={(value) => update("destination", value)}
              />
              <FilterSelect
                label="Disposition"
                value={query.disposition}
                options={values(filters.data?.dispositions)}
                onChange={(value) => update("disposition", value)}
              />
              <FilterSelect
                label="Outcome"
                value={query.outcome}
                options={values(filters.data?.outcomes)}
                onChange={(value) => update("outcome", value)}
              />
            </div>
          </div>
          <div className="border-t px-5 py-4">
            <Button
              type="button"
              variant="outline"
              className="w-full gap-1.5"
              disabled={!hasSecondaryFilters}
              onClick={clearFilters}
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

function FilterSelect({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value?: string;
  options: string[];
  onChange: (value: string) => void;
}) {
  return (
    <Select value={value || "all"} onValueChange={onChange}>
      <SelectTrigger aria-label={label} className="w-full">
        <SelectValue placeholder={label} />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="all">All {label.toLowerCase()}s</SelectItem>
        {options.map((option) => (
          <SelectItem key={option} value={option}>
            {option}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
