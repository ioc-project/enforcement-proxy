import { useEffect, useMemo, useRef, useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import {
  ArrowRight,
  FilterX,
  RefreshCw,
  Search,
  SlidersHorizontal,
} from "lucide-react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { ApiStateHandler } from "@/components/api-state-handler";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { DataTable } from "@/components/ui/data-table";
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
import {
  Tooltip as UiTooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { useAuditFilters, useAuditRecords } from "@/queries/audit";
import { auditRecordPath } from "@/router/paths";
import {
  enumLabel,
  observationLabel,
  type AuditRecord,
} from "@/types/api/audit";

const PAGE_SIZE = 10;
const PAGE_SIZE_OPTIONS = [10, 20, 30, 40, 50];
const values = (items?: { value?: string }[]) =>
  items?.map((item) => item.value || "").filter(Boolean) ?? [];

function RecordBadge({ value }: { value?: string }) {
  const label = enumLabel(value);
  const color =
    label === "BLOCKED"
      ? "border-red-500/30 text-red-300"
      : label === "ALLOWED"
        ? "border-emerald-500/30 text-emerald-300"
        : label === "DEGRADED"
          ? "border-amber-500/30 text-amber-300"
          : "text-muted-foreground";
  return (
    <Badge variant="outline" className={color}>
      {label}
    </Badge>
  );
}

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
                className="whitespace-normal break-all border-cyan-500/30 px-2 py-0.5 font-mono text-xs text-cyan-200"
              >
                {source}
              </Badge>
              <ArrowRight
                aria-hidden="true"
                className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
              />
              <Badge
                variant="outline"
                className="whitespace-normal break-all border-violet-500/30 px-2 py-0.5 font-mono text-xs text-violet-200"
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
              className="shrink-0 px-1.5 py-0 font-mono text-[10px]"
              title={row.original.protocol}
            >
              {row.original.protocol || "—"}
            </Badge>
            <span
              className="min-w-0 truncate font-mono text-xs text-muted-foreground"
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
          <span className="text-xs">{observationLabel(row.original)}</span>
        ),
      },
      {
        id: "disposition",
        header: "CF disposition",
        cell: ({ row }) =>
          row.original.responseObservation ? (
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
          row.original.authorization || row.original.responseObservation ? (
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
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold">Audit records</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Browse persisted evidence and open a record for all available
            detail.
          </p>
        </div>
        <UiTooltip>
          <TooltipTrigger asChild>
            <Button
              variant="outline"
              size="icon"
              aria-label="Refresh audit records"
              onClick={() => void handleRefresh()}
              disabled={isRefreshing}
              className="cursor-pointer"
            >
              <RefreshCw
                className={`h-4 w-4 ${isRefreshing ? "animate-spin" : ""}`}
              />
            </Button>
          </TooltipTrigger>
          <TooltipContent>
            <p>Refresh</p>
          </TooltipContent>
        </UiTooltip>
      </div>
      <Card className="gap-0 py-0">
        <CardContent className="flex flex-col gap-3 px-5 py-4 lg:flex-row lg:items-center lg:gap-2">
          <div className="relative w-full lg:w-80 lg:shrink-0">
            <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              aria-label="Search audit records"
              placeholder="Search audit records..."
              value={searchParam}
              onChange={(event) => update("search", event.target.value, true)}
              className="min-w-0 pl-9"
            />
          </div>
          <div className="flex min-w-0 flex-1 items-center justify-end gap-2">
            {params.size > 0 && (
              <Button
                variant="ghost"
                size="sm"
                className="shrink-0"
                onClick={clearFilters}
              >
                <FilterX className="h-3.5 w-3.5" />
                Clear
              </Button>
            )}
            <Button
              type="button"
              variant="outline"
              size="sm"
              aria-pressed={hasSecondaryFilters}
              className={cn(
                "gap-1.5 text-xs capitalize",
                hasSecondaryFilters &&
                  "border-primary/40 bg-primary/10 text-primary hover:bg-primary/15",
              )}
              onClick={() => setFiltersOpen(true)}
            >
              <SlidersHorizontal className="h-3.5 w-3.5" />
              Other filters
            </Button>
          </div>
        </CardContent>
      </Card>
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
      <Card className="gap-0 overflow-hidden py-0">
        <ApiStateHandler
          isLoading={records.isPending}
          isError={records.isError && !records.data}
          error={records.error}
          errorTitle="Audit records unavailable"
          onRetry={() => void records.refetch()}
        >
          {records.isError && records.data && (
            <p role="alert" className="mb-3 text-sm text-destructive">
              Refresh failed. Showing the last successful results.
            </p>
          )}
          <div className="p-3">
            <DataTable
              columns={columns}
              data={records.data?.records ?? []}
              hideSearch
              tableClassName="[&_th]:text-center [&_td]:text-center"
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
                <p className="py-6 text-sm text-muted-foreground">
                  No audit records match these filters.
                </p>
              }
            />
          </div>
        </ApiStateHandler>
      </Card>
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
