import { memo } from "react";
import { ArrowRight, ExternalLink, Workflow } from "lucide-react";
import { Link, type To } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { DateHover } from "@/components/ui/date-hover";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { formatCount } from "@/types/api/audit";
import type {
  AuditFlowSummary,
  AuditFlowOutcomeCounts,
} from "@/types/api/audit-flow";

export const outcomeCounters = [
  {
    key: "allowed",
    label: "Allowed",
    color: "text-emerald-300",
    badge: "border-emerald-500/30 bg-emerald-500/10 text-emerald-200",
  },
  {
    key: "blocked",
    label: "Blocked",
    color: "text-red-300",
    badge: "border-red-500/30 bg-red-500/10 text-red-200",
  },
  {
    key: "degraded",
    label: "Degraded",
    color: "text-amber-300",
    badge: "border-amber-500/30 bg-amber-500/10 text-amber-200",
  },
  {
    key: "unsupported",
    label: "Unsupported",
    color: "text-violet-300",
    badge: "border-violet-500/30 bg-violet-500/10 text-violet-200",
  },
  {
    key: "unspecified",
    label: "Unspecified",
    color: "text-muted-foreground",
    badge: "border-border text-muted-foreground",
  },
] as const;

export function OutcomeCounters({
  outcomes,
}: {
  outcomes?: AuditFlowOutcomeCounts;
}) {
  return (
    <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs">
      {outcomeCounters
        .filter(({ key }) => formatCount(outcomes?.[key]) > 0)
        .map(({ key, label, color }) => (
          <span key={key} className={color}>
            <span className="font-mono font-semibold tabular-nums">
              {formatCount(outcomes?.[key])}
            </span>{" "}
            {label}
          </span>
        ))}
    </div>
  );
}

function shortIdentifier(value: string) {
  return value.length > 20 ? `${value.slice(0, 8)}…${value.slice(-6)}` : value;
}

function IdentifierSummary({
  label,
  values,
}: {
  label: string;
  values: string[];
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          tabIndex={0}
          aria-label={`${label} ${values.join(", ")}`}
          className="inline-flex min-w-0 cursor-help items-center gap-1.5 rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="shrink-0">{label}</span>
          <code className="text-[11px] text-foreground/75 normal-case">
            {shortIdentifier(values[0])}
          </code>
          {values.length > 1 && <span>+{values.length - 1}</span>}
        </span>
      </TooltipTrigger>
      <TooltipContent className="max-w-[min(440px,90vw)] space-y-1">
        {values.map((value) => (
          <code key={value} className="block break-all normal-case">
            {value}
          </code>
        ))}
      </TooltipContent>
    </Tooltip>
  );
}

export const FlowOverviewCard = memo(function FlowOverviewCard({
  summary,
  detailTo,
}: {
  summary: AuditFlowSummary;
  detailTo?: To;
}) {
  const records = formatCount(summary.recordCount);
  const spans = formatCount(summary.spanCount);
  const agents = summary.agentIds?.length ?? 0;
  const protocols = summary.protocols?.length
    ? summary.protocols
    : summary.firstProtocol
      ? [summary.firstProtocol]
      : [];
  const outcomes = outcomeCounters.filter(
    ({ key }) => formatCount(summary.outcomes?.[key]) > 0,
  );
  const body = (
    <div className="relative z-10 space-y-3">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <Workflow
            className="h-4 w-4 shrink-0 text-cyan-300"
            aria-hidden="true"
          />
          <Badge
            variant="outline"
            className="max-w-full whitespace-normal break-all border-cyan-400/25 bg-cyan-400/5 text-xs text-cyan-100 normal-case"
          >
            {summary.firstSourceAgentId || "Unknown source"}
          </Badge>
          <ArrowRight
            className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
            aria-hidden="true"
          />
          <Badge
            variant="outline"
            className="max-w-full whitespace-normal break-all border-violet-400/25 bg-violet-400/5 text-xs text-violet-100 normal-case"
          >
            {summary.firstDestinationAgentId || "Unknown destination"}
          </Badge>
        </div>
        <div
          className="flex flex-wrap items-center gap-1.5"
          aria-label="Applied outcomes"
        >
          {outcomes.length ? (
            outcomes.map(({ key, label, badge }) => (
              <Badge
                key={key}
                variant="outline"
                className={cn("gap-1.5 text-[11px]", badge)}
              >
                {label}{" "}
                <span className="font-mono tabular-nums">
                  {formatCount(summary.outcomes?.[key])}
                </span>
              </Badge>
            ))
          ) : (
            <span className="text-xs text-muted-foreground">
              No outcomes recorded
            </span>
          )}
          {detailTo && (
            <ExternalLink
              className="ml-1 h-3.5 w-3.5 text-muted-foreground"
              aria-hidden="true"
            />
          )}
        </div>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-foreground/75">
        <span>
          {records} audit {records === 1 ? "record" : "records"}
        </span>
        <span>
          {agents} {agents === 1 ? "agent" : "agents"}
        </span>
        <span>
          {spans} activity {spans === 1 ? "span" : "spans"}
        </span>
        <span className="h-3 w-px bg-border" aria-hidden="true" />
        {protocols.length ? (
          protocols.map((protocol) => (
            <Badge
              key={protocol}
              variant="outline"
              className="font-mono text-[10px] normal-case"
            >
              {protocol}
            </Badge>
          ))
        ) : (
          <span className="text-muted-foreground">Protocol not recorded</span>
        )}
        {!detailTo && (
          <code className="break-all text-xs text-muted-foreground normal-case">
            {summary.firstRoute || "Route not recorded"}
          </code>
        )}
      </div>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-1.5 border-t border-border/60 pt-2 text-xs text-muted-foreground">
        <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1.5">
          {detailTo && summary.traceId && (
            <IdentifierSummary label="Trace ID" values={[summary.traceId]} />
          )}
          {summary.masIds?.length ? (
            <IdentifierSummary label="MAS" values={summary.masIds} />
          ) : (
            <span>MAS not recorded</span>
          )}
        </div>
        <div className="flex flex-wrap gap-x-3 gap-y-1">
          <span className="inline-flex items-center gap-1.5">
            First recorded <DateHover date={summary.firstRecordedAt} />
          </span>
          <span className="inline-flex items-center gap-1.5">
            Last recorded <DateHover date={summary.lastRecordedAt} />
          </span>
        </div>
      </div>
    </div>
  );
  return (
    <Card
      className={cn(
        "relative gap-0 overflow-hidden px-4 py-0",
        detailTo && "transition-colors hover:bg-muted/15",
      )}
      data-testid="audit-flow-card"
    >
      {detailTo ? (
        <Link
          to={detailTo}
          aria-label={`Open audit flow ${summary.traceId}`}
          className="block min-w-0 cursor-pointer rounded-sm py-3 text-left after:absolute after:inset-0 after:z-0 after:content-[''] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {body}
        </Link>
      ) : (
        <div className="min-w-0 py-4">{body}</div>
      )}
    </Card>
  );
});
