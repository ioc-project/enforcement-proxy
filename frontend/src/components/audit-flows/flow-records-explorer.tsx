/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { ChevronRight, ExternalLink, Logs } from "lucide-react";
import { useRef } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { ApiStateHandler } from "@/components/api-state-handler";
import { FlowPagination } from "@/components/audit-flows/flow-pagination";
import { AgentPair } from "@/components/audit-flows/agent-pair";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  CardDescription,
} from "@/components/ui/card";
import { DateHover } from "@/components/ui/date-hover";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "@/components/ui/sheet";
import { cn } from "@/lib/utils";
import { AuditRecordDetailPage } from "@/pages/audit-record-detail-page";
import { useAuditFlowRecords } from "@/queries/audit-flows";
import { auditRecordPath } from "@/router/paths";
import {
  enumLabel,
  hasAppliedOutcome,
  observationLabel,
  isObservation,
  middlewareTarget,
  middlewareSummary,
} from "@/types/api/audit";
import { outcomeCounters } from "@/components/audit-flows/flow-overview-card";

export function FlowRecordsExplorer({
  id,
  page,
  pageSize,
  selected,
  onSelect,
  onPage,
  onPageSize,
  returnTo,
}: {
  id: string;
  page: number;
  pageSize: number;
  selected: string;
  onSelect: (id: string) => void;
  onPage: (page: number) => void;
  onPageSize: (size: number) => void;
  returnTo: string;
}) {
  const query = useAuditFlowRecords(id, page, pageSize);
  const [params] = useSearchParams();
  const recordTab = params.get("record_tab");
  const detailPath =
    auditRecordPath(selected) +
    (recordTab === "captures" || recordTab === "metadata"
      ? `?tab=${recordTab}`
      : "");
  const selectedButton = useRef<HTMLButtonElement | null>(null);
  return (
    <div className="space-y-4">
      <Card className="gap-0 py-4">
        <CardHeader className="gap-1 border-b px-4 pb-4">
          <CardTitle className="flex items-center gap-2 text-sm">
            <Logs className="h-4 w-4 text-cyan-300" aria-hidden="true" />
            Records in this flow
          </CardTitle>
          <CardDescription>
            {query.data
              ? `${query.data.records.length ? (page - 1) * pageSize + 1 : 0}–${query.data.records.length ? (page - 1) * pageSize + query.data.records.length : 0} of ${query.data.total} ${query.data.total === 1 ? "record" : "records"} · First to last`
              : "Chronological proxy operations"}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-2 px-4 pt-4">
          <ApiStateHandler
            isLoading={query.isPending}
            isError={query.isError}
            error={query.error}
            isEmpty={!query.data?.records.length}
            emptyMessage="No audit records on this page."
            onRetry={() => void query.refetch()}
            isRetrying={query.isFetching}
          >
            {query.data?.records.map((record) => {
              const outcome = outcomeCounters.find(
                (item) =>
                  item.key === enumLabel(record.appliedOutcome).toLowerCase(),
              );
              return (
                <button
                  key={record.auditRecordId}
                  ref={(node) => {
                    if (node && selected === record.auditRecordId)
                      selectedButton.current = node;
                  }}
                  type="button"
                  aria-label={`Inspect audit record ${record.auditRecordId}`}
                  aria-pressed={selected === record.auditRecordId}
                  onClick={(event) => {
                    selectedButton.current = event.currentTarget;
                    onSelect(record.auditRecordId!);
                  }}
                  className={cn(
                    "w-full cursor-pointer rounded-lg border bg-background/35 p-3 text-left transition-colors hover:border-cyan-400/35 hover:bg-muted/25 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                    selected === record.auditRecordId &&
                      "border-cyan-400/55 bg-cyan-500/[0.08] ring-1 ring-cyan-400/25",
                  )}
                >
                  <div className="space-y-2">
                    <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
                      <AgentPair
                        source={record.sourceAgentId}
                        destination={record.destinationAgentId}
                      />
                      <div className="flex flex-wrap items-center gap-2">
                        {isObservation(record) && (
                          <Badge
                            variant="outline"
                            className="text-[11px] text-muted-foreground"
                          >
                            {observationLabel(record)}
                          </Badge>
                        )}
                        <Badge
                          variant="outline"
                          className={cn(
                            "capitalize text-[11px]",
                            outcome?.badge,
                          )}
                        >
                          {isObservation(record) && !hasAppliedOutcome(record)
                            ? "Execution not observed"
                            : (outcome?.label ??
                              enumLabel(record.appliedOutcome).toLowerCase())}
                        </Badge>
                        {(!isObservation(record) ||
                          hasAppliedOutcome(record)) && (
                          <Badge
                            variant="outline"
                            className="text-[11px] text-muted-foreground capitalize"
                          >
                            Upstream{" "}
                            {enumLabel(record.upstreamInvocation).toLowerCase()}
                          </Badge>
                        )}
                        <ChevronRight
                          className="h-3.5 w-3.5 text-muted-foreground"
                          aria-hidden="true"
                        />
                      </div>
                    </div>
                    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-1 text-xs text-muted-foreground">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <Badge
                          variant="outline"
                          className="font-mono text-[10px] normal-case"
                        >
                          {record.protocol || "—"}
                        </Badge>
                        <span className="break-all font-mono normal-case">
                          {middlewareTarget(record) ||
                            record.route ||
                            "Route not recorded"}
                        </span>
                        {middlewareSummary(record) && (
                          <span className="normal-case">
                            {middlewareSummary(record)}
                          </span>
                        )}
                      </div>
                      <DateHover
                        date={record.recordedAt}
                        className="shrink-0"
                      />
                    </div>
                  </div>
                </button>
              );
            })}
          </ApiStateHandler>
          {query.data && !query.isError && (
            <div className="mt-4 border-t pt-3">
              <FlowPagination
                page={page}
                pageSize={pageSize}
                total={query.data.total}
                subject="records"
                onPageChange={onPage}
                onPageSizeChange={onPageSize}
              />
            </div>
          )}
        </CardContent>
      </Card>
      <Sheet
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) onSelect("");
        }}
      >
        <SheetContent
          className="w-[80vw] gap-0 sm:max-w-none capitalize"
          onCloseAutoFocus={(event) => {
            if (selectedButton.current?.isConnected) {
              event.preventDefault();
              selectedButton.current.focus();
            }
          }}
        >
          <SheetHeader className="shrink-0 border-b px-6 py-5 pr-12">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <SheetTitle>Selected audit record</SheetTitle>
              <Button asChild variant="outline" size="sm">
                <Link to={detailPath} state={{ returnTo }}>
                  <ExternalLink className="h-3.5 w-3.5" />
                  Open full details
                </Link>
              </Button>
            </div>
            <SheetDescription className="break-all font-mono text-xs normal-case">
              {selected}
            </SheetDescription>
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto p-6">
            {selected && (
              <AuditRecordDetailPage
                key={selected}
                recordId={selected}
                embedded
                expectedTraceId={id}
              />
            )}
          </div>
        </SheetContent>
      </Sheet>
    </div>
  );
}
