/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import {
  ArrowRight,
  CheckCircle2,
  ChevronRight,
  RefreshCw,
  FileText,
  GitBranch,
  Home,
  Route,
  ShieldAlert,
  ShieldCheck,
  XCircle,
  type LucideIcon,
} from "lucide-react";
import { useState, type ReactNode } from "react";
import {
  Link,
  useLocation,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { toast } from "sonner";
import type { V1CapturedForm } from "@/api/generated/proxy/audit_service.api";
import { ApiStateHandler } from "@/components/api-state-handler";
import { AgentPair } from "@/components/audit-flows/agent-pair";
import { CopyValueButton } from "@/components/copy-value-button";
import { RecordBadge } from "@/components/record-badge";
import { RetainedBody } from "@/components/retained-body";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { DateHover } from "@/components/ui/date-hover";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { useAuditRecord } from "@/queries/audit";
import { PATHS, auditFlowPath, auditRecordPath } from "@/router/paths";
import {
  enumLabel,
  observationLabel,
  isObservation,
  isResponseObservation,
  middlewareTarget,
  requestStatus,
  hasAppliedOutcome,
} from "@/types/api/audit";

type AuditDetailTab = "record" | "captures" | "metadata";

function SectionCard({
  title,
  icon: Icon,
  subtitle,
  actions,
  children,
}: {
  title: ReactNode;
  icon: LucideIcon;
  subtitle?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="rounded-lg border bg-card">
      <div className="flex flex-wrap items-start justify-between gap-3 border-b px-4 py-3">
        <div className="flex min-w-0 items-start gap-2.5">
          <Icon className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
          <div className="min-w-0">
            <h2 className="text-sm font-semibold">{title}</h2>
            {subtitle && (
              <div className="mt-0.5 text-xs text-muted-foreground">
                {subtitle}
              </div>
            )}
          </div>
        </div>
        {actions && <div className="flex items-center gap-2">{actions}</div>}
      </div>
      <div className="p-4">{children}</div>
    </section>
  );
}

type Fact = {
  label: string;
  value?: string | number | boolean;
  code?: boolean;
  rawLabel?: boolean;
  date?: string;
};

function FactRow({ label, value, code = false, rawLabel = false, date }: Fact) {
  const present = value !== undefined && value !== "";
  const display = present ? String(value) : "Not available";

  return (
    <div
      className={cn(
        "grid gap-1 px-3 py-2 text-sm sm:gap-3",
        rawLabel
          ? "sm:grid-cols-[minmax(320px,1fr)_minmax(400px,1.5fr)] sm:gap-6"
          : "sm:grid-cols-[150px_1fr]",
      )}
    >
      <dt
        className={cn(
          "break-all text-xs text-muted-foreground",
          rawLabel &&
            "flex min-w-0 items-start justify-between gap-2 font-mono normal-case",
        )}
      >
        <span className="min-w-0 self-center">{label}</span>
      </dt>
      <dd
        className={cn(
          "flex min-w-0 items-start justify-between gap-2 break-all text-xs text-foreground/80 normal-case",
          code && "font-mono normal-case",
        )}
        title={date ? undefined : display}
      >
        {date ? (
          <time dateTime={date}>
            <DateHover date={date} className="capitalize" />
          </time>
        ) : (
          <span className={cn("min-w-0 self-center", !present && "capitalize")}>
            {display}
          </span>
        )}
        {code && present && <CopyValueButton label={label} value={display} />}
      </dd>
    </div>
  );
}

function FactList({ facts, className }: { facts: Fact[]; className?: string }) {
  return (
    <dl
      className={cn(
        "divide-y overflow-hidden rounded-md border bg-muted/10",
        className,
      )}
    >
      {facts.map((fact) => (
        <FactRow key={fact.label} {...fact} />
      ))}
    </dl>
  );
}

function OptionalFacts({ title, facts }: { title: string; facts: Fact[] }) {
  const count = facts.filter(
    (fact) => fact.value !== undefined && fact.value !== "",
  ).length;
  return (
    <Accordion
      key={`${title}-${count}`}
      type="single"
      collapsible
      defaultValue={count ? "fields" : undefined}
      className="mt-3 rounded-md border bg-muted/10 px-3"
    >
      <AccordionItem value="fields">
        <AccordionTrigger className="py-3 text-xs text-muted-foreground capitalize">
          {title}
          <span className="ml-auto text-[11px] tabular-nums">
            {count} available
          </span>
        </AccordionTrigger>
        <AccordionContent>
          <FactList facts={facts} />
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}

function EmptyForm({ title, message }: { title: string; message: string }) {
  return (
    <Accordion
      type="single"
      collapsible
      className="rounded-lg border bg-card px-4"
    >
      <AccordionItem value="empty">
        <AccordionTrigger className="py-3 text-sm text-muted-foreground capitalize">
          <span className="inline-flex items-center gap-2">
            <FileText className="size-4" aria-hidden="true" />
            {title}
          </span>
          <span className="ml-auto text-xs">Not recorded</span>
        </AccordionTrigger>
        <AccordionContent className="text-xs text-muted-foreground">
          {message}
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}

function MetricTile({
  label,
  icon: Icon,
  children,
}: {
  label: string;
  icon: LucideIcon;
  children: ReactNode;
}) {
  return (
    <div className="min-w-0 rounded-md border bg-muted/10 px-3 py-2.5">
      <div className="flex items-center gap-1.5 text-[10px] font-bold capitalize tracking-widest text-muted-foreground">
        <Icon className="h-3.5 w-3.5" />
        {label}
      </div>
      <div className="mt-2 min-h-5 text-sm font-medium">{children}</div>
    </div>
  );
}

function readableEnum(value?: string) {
  return enumLabel(value)
    .toLowerCase()
    .replace(/\b\w/g, (letter) => letter.toUpperCase());
}

function captureText(body: unknown): string | null {
  if (typeof body !== "string" || body === "") return null;
  try {
    const bytes = Uint8Array.from(atob(body), (character) =>
      character.charCodeAt(0),
    );
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return null;
  }
}

function compactAuditRecordId(value?: string) {
  if (!value) return "Audit record";
  if (value.length <= 18) return value;
  return `${value.slice(0, 8)}...${value.slice(-5)}`;
}

function CapturedFormCard({
  title,
  form,
}: {
  title: string;
  form?: V1CapturedForm;
}) {
  const text = captureText(form?.body);
  return (
    <SectionCard
      title={title}
      icon={FileText}
      subtitle="Bounded, possibly redacted evidence retained by the proxy"
    >
      <div className="space-y-4">
        {!form ? (
          <p className="text-sm text-muted-foreground">No form recorded.</p>
        ) : (
          <>
            <dl className="grid grid-cols-2 gap-3 xl:grid-cols-4">
              {[
                { label: "Content type", value: form.contentType },
                {
                  label: "Original body bytes",
                  value: form.originalBodyBytes,
                },
                { label: "Redacted", value: form.redacted ? "Yes" : "No" },
                { label: "Truncated", value: form.truncated ? "Yes" : "No" },
              ].map((fact) => (
                <div key={fact.label} className="min-w-0">
                  <dt className="text-[11px] text-muted-foreground">
                    {fact.label}
                  </dt>
                  <dd className="mt-1 break-all font-mono text-xs normal-case">
                    {fact.value ?? "Not available"}
                  </dd>
                </div>
              ))}
            </dl>
            {(form.fabricOriginId || form.fabricOriginAttestation) && (
              <OptionalFacts
                title="Fabric provenance"
                facts={[
                  {
                    label: "Fabric origin ID",
                    value: form.fabricOriginId,
                    code: true,
                  },
                  {
                    label: "Fabric origin attestation",
                    value: form.fabricOriginAttestation,
                    code: true,
                  },
                ]}
              />
            )}
            {text !== null ? (
              <div>
                <p className="mb-2 text-xs text-muted-foreground">
                  Retained body
                </p>
                <RetainedBody key={text} text={text} />
              </div>
            ) : typeof form.body === "string" && form.body !== "" ? (
              <div>
                <p className="mb-2 text-xs text-muted-foreground">
                  Retained body (base64; not valid UTF-8)
                </p>
                <RetainedBody text={form.body} base64 />
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">
                No UTF-8 body is available to display. Empty bytes may mean
                capture was omitted or redacted.
              </p>
            )}
          </>
        )}
      </div>
    </SectionCard>
  );
}

export function AuditRecordDetailPage({
  recordId,
  embedded = false,
  expectedTraceId,
}: { recordId?: string; embedded?: boolean; expectedTraceId?: string } = {}) {
  const { auditRecordId: routeRecordId } = useParams();
  const auditRecordId = recordId ?? routeRecordId;
  const location = useLocation();
  const returnTo =
    typeof location.state?.returnTo === "string" &&
    (location.state.returnTo === PATHS.auditRecords ||
      location.state.returnTo.startsWith(`${PATHS.auditRecords}?`) ||
      location.state.returnTo.startsWith(`${PATHS.auditFlows}/`))
      ? location.state.returnTo
      : PATHS.auditRecords;
  const recordQuery = useAuditRecord(auditRecordId);
  const record = recordQuery.data;
  const authorization =
    record?.authorization || record?.responseObservation?.authorization;
  const endpointObservation = record ? isObservation(record) : false;
  const middleware =
    record?.middlewareAuthorization || record?.middlewareResponseObservation;
  const middlewareResponse = record?.middlewareResponseObservation;
  const status = record ? requestStatus(record) : undefined;
  const [params, setParams] = useSearchParams();
  const tabKey = embedded ? "record_tab" : "tab";
  const selectedTab = params.get(tabKey);
  const activeTab: AuditDetailTab =
    selectedTab === "captures" || selectedTab === "metadata"
      ? selectedTab
      : "record";
  const [isRefreshing, setIsRefreshing] = useState(false);
  const handleRefresh = async () => {
    setIsRefreshing(true);
    try {
      const result = await recordQuery.refetch();
      if (result.error) toast.error("Failed to refresh audit record");
      else toast.success("Audit record refreshed");
    } catch {
      toast.error("Failed to refresh audit record");
    } finally {
      setIsRefreshing(false);
    }
  };
  const setActiveTab = (value: string) =>
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        if (value === "record") next.delete(tabKey);
        else next.set(tabKey, value);
        return next;
      },
      { replace: true },
    );
  const notFound =
    (recordQuery.error as (Error & { status?: number }) | null)?.status === 404;

  if (
    embedded &&
    record &&
    expectedTraceId &&
    record.traceId !== expectedTraceId
  ) {
    return (
      <div
        role="alert"
        className="rounded-lg border p-6 text-sm text-muted-foreground"
      >
        This audit record does not belong to the selected flow.
      </div>
    );
  }

  if (notFound) {
    return (
      <div className="mx-auto max-w-2xl space-y-4 py-16">
        <p className="font-mono text-xs text-cyan-300">Audit record / 404</p>
        {embedded ? (
          <h2 className="text-2xl font-bold">Record not found</h2>
        ) : (
          <h1 className="text-2xl font-bold">Record not found</h1>
        )}
        <p className="text-sm text-muted-foreground">
          This ID does not match a persisted audit record.
        </p>
        <Button asChild>
          <Link to={returnTo}>Back to audit records</Link>
        </Button>
      </div>
    );
  }

  return (
    <div className="space-y-6 capitalize">
      {!embedded && (
        <>
          <nav
            className="mb-2 flex items-center gap-1 text-sm capitalize"
            aria-label="Breadcrumb"
          >
            <Link
              to={PATHS.dashboard}
              className="text-muted-foreground transition-colors hover:text-foreground"
              aria-label="Dashboard"
            >
              <Home className="h-3.5 w-3.5" />
            </Link>
            <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/50" />
            <Link
              to={returnTo}
              className="text-muted-foreground transition-colors hover:text-foreground"
            >
              {returnTo.startsWith(`${PATHS.auditFlows}/`)
                ? "Audit flows"
                : "Audit records"}
            </Link>
            <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/50" />
            <span className="font-medium text-foreground" aria-current="page">
              Details
            </span>
          </nav>
          <div className="space-y-2">
            <h1 className="text-2xl font-bold">Audit Record Details</h1>
            <p className="text-muted-foreground">
              Enforcement evidence and mediation effects recorded for one proxy
              operation.
            </p>
          </div>
        </>
      )}
      <ApiStateHandler
        isLoading={recordQuery.isPending}
        isError={recordQuery.isError}
        error={recordQuery.error}
        errorTitle="Record unavailable"
        onRetry={() => void recordQuery.refetch()}
        isRetrying={recordQuery.isFetching}
      >
        {record && (
          <div className="space-y-4">
            <SectionCard
              title={
                <>
                  Audit record{" "}
                  <span
                    className="font-mono normal-case"
                    title={record.auditRecordId}
                  >
                    {compactAuditRecordId(record.auditRecordId)}
                  </span>
                </>
              }
              icon={Route}
              subtitle={
                <span className="inline-flex flex-wrap items-center gap-2">
                  <span>{observationLabel(record)}</span>
                  <span aria-hidden="true">·</span>
                  <time dateTime={record.recordedAt}>
                    <DateHover date={record.recordedAt} />
                  </time>
                </span>
              }
              actions={
                <>
                  {record.auditRecordId && (
                    <CopyValueButton
                      label="Audit record ID"
                      value={record.auditRecordId}
                    />
                  )}
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label="Refresh audit record"
                        disabled={isRefreshing || recordQuery.isFetching}
                        onClick={() => void handleRefresh()}
                      >
                        <RefreshCw
                          className={cn(
                            "h-3.5 w-3.5",
                            recordQuery.isFetching &&
                              "animate-spin motion-reduce:animate-none",
                          )}
                        />
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent>Refresh audit record</TooltipContent>
                  </Tooltip>
                </>
              }
            >
              <div className="space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <AgentPair
                    source={record.sourceAgentId}
                    destination={record.destinationAgentId}
                  />
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                    <Badge
                      variant="outline"
                      className="font-mono text-xs normal-case"
                    >
                      {record.protocol || "Unknown protocol"}
                    </Badge>
                    <p className="break-all font-mono text-xs text-muted-foreground normal-case">
                      {middlewareTarget(record) ||
                        record.route ||
                        "Route not recorded"}
                    </p>
                  </div>
                </div>
                <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-4">
                  <MetricTile label="Disposition" icon={ShieldCheck}>
                    {isResponseObservation(record) ? (
                      <span>Not a decision</span>
                    ) : (
                      <RecordBadge value={record.returnedDisposition} />
                    )}
                  </MetricTile>
                  <MetricTile
                    label="Applied outcome"
                    icon={
                      record.appliedOutcome === "APPLIED_OUTCOME_BLOCKED"
                        ? XCircle
                        : record.appliedOutcome === "APPLIED_OUTCOME_ALLOWED"
                          ? CheckCircle2
                          : ShieldAlert
                    }
                  >
                    {endpointObservation && !hasAppliedOutcome(record) ? (
                      <span>Execution not observed</span>
                    ) : (
                      <RecordBadge value={record.appliedOutcome} />
                    )}
                  </MetricTile>
                  <MetricTile label="Upstream" icon={GitBranch}>
                    <span className="capitalize">
                      {endpointObservation && !hasAppliedOutcome(record)
                        ? "Not observed"
                        : readableEnum(record.upstreamInvocation)}
                    </span>
                  </MetricTile>
                  <MetricTile label="Audit flow" icon={GitBranch}>
                    {record.traceId?.trim() ? (
                      <Link
                        className="block truncate font-mono text-xs text-cyan-300 normal-case hover:underline"
                        title={record.traceId}
                        to={auditFlowPath(record.traceId)}
                      >
                        {record.traceId}
                      </Link>
                    ) : (
                      <span>-</span>
                    )}
                  </MetricTile>
                </div>
              </div>
            </SectionCard>

            {middleware && (
              <SectionCard title={observationLabel(record)} icon={GitBranch}>
                <FactList
                  facts={[
                    {
                      label: "Evaluation ID",
                      value: middleware.context?.evaluationId,
                      code: true,
                    },
                    {
                      label: "Request ID",
                      value: middleware.context?.requestId,
                      code: true,
                    },
                    {
                      label: "Gateway ID",
                      value: middleware.context?.gatewayId,
                      code: true,
                    },
                    {
                      label: "Sandbox ID",
                      value: middleware.context?.sandboxId,
                      code: true,
                    },
                    {
                      label: "Target",
                      value: middlewareTarget(record),
                      code: true,
                    },
                    { label: "Latency (ms)", value: status?.latencyMs },
                    ...(middlewareResponse
                      ? [
                          {
                            label: "HTTP status",
                            value: status?.statusCode || "Not observed",
                          },
                          {
                            label: "Terminal",
                            value: middlewareResponse.terminal,
                          },
                          {
                            label: "Body observed",
                            value: middlewareResponse.bodyObserved
                              ? "Yes"
                              : "No",
                          },
                          {
                            label: "Stream complete",
                            value: middlewareResponse.streamComplete
                              ? "Yes"
                              : "No",
                          },
                          {
                            label: "Started at",
                            date: middlewareResponse.startedAt,
                          },
                          {
                            label: "Completed at",
                            date: middlewareResponse.completedAt,
                          },
                        ]
                      : []),
                  ]}
                />
                {(!middlewareResponse || status?.authorizationRecordId) && (
                  <Link
                    className="mt-3 inline-flex items-center gap-2 text-sm text-cyan-300 underline"
                    to={
                      middlewareResponse
                        ? auditRecordPath(status?.authorizationRecordId || "")
                        : `${PATHS.auditRecords}?authorization_record_id=${encodeURIComponent(record.auditRecordId || "")}`
                    }
                  >
                    <ArrowRight className="h-4 w-4" />
                    {middlewareResponse
                      ? "View authorization"
                      : "View linked observations"}
                  </Link>
                )}
              </SectionCard>
            )}

            {authorization && (
              <SectionCard title={observationLabel(record)} icon={GitBranch}>
                <FactList
                  facts={[
                    {
                      label: "Evaluation ID",
                      value: authorization.evaluationId,
                      code: true,
                    },
                    {
                      label: "Message ID",
                      value: authorization.messageId,
                      code: true,
                    },
                    {
                      label: "Send trace ID",
                      value: authorization.sendTraceId,
                      code: true,
                    },
                    {
                      label: "Send span ID",
                      value: authorization.sendSpanId,
                      code: true,
                    },
                    {
                      label: "Latency (ms)",
                      value:
                        record.responseObservation?.latencyMs ??
                        authorization.latencyMs,
                    },
                    {
                      label: "Response error",
                      value: record.responseObservation?.errorCode,
                    },
                  ]}
                />
                <Link
                  className="mt-3 inline-flex items-center gap-2 text-sm text-cyan-300 underline"
                  to={
                    record.responseObservation
                      ? auditRecordPath(
                          record.responseObservation.authorizationRecordId ||
                            "",
                        )
                      : `${PATHS.auditRecords}?authorization_record_id=${encodeURIComponent(record.auditRecordId || "")}`
                  }
                >
                  <ArrowRight className="h-4 w-4" />
                  {record.responseObservation
                    ? "View authorization"
                    : "View linked replies"}
                </Link>
              </SectionCard>
            )}

            <Tabs
              value={activeTab}
              onValueChange={setActiveTab}
              className="space-y-3"
            >
              <TabsList variant="underline" className="overflow-x-auto">
                <TabsTrigger value="record" className="capitalize">
                  <Route className="h-3.5 w-3.5" />
                  Record
                </TabsTrigger>
                <TabsTrigger value="captures" className="capitalize">
                  <FileText className="h-3.5 w-3.5" />
                  Captures
                </TabsTrigger>
                <TabsTrigger value="metadata" className="capitalize">
                  <GitBranch className="h-3.5 w-3.5" />
                  Metadata
                </TabsTrigger>
              </TabsList>

              <TabsContent value="record" className="grid gap-4 lg:grid-cols-2">
                <SectionCard title="Identity and correlation" icon={GitBranch}>
                  <FactList
                    facts={[
                      {
                        label: "Audit record ID",
                        value: record.auditRecordId,
                        code: true,
                      },
                      {
                        label: "Recorded at",
                        date: record.recordedAt,
                      },
                      {
                        label: "Trace ID",
                        value: record.traceId,
                        code: true,
                      },
                      {
                        label: "Activity span ID",
                        value: record.spanId,
                        code: true,
                      },
                      { label: "MAS ID", value: record.masId, code: true },
                      {
                        label: "Source agent ID",
                        value: record.sourceAgentId,
                        code: true,
                      },
                      {
                        label: "Destination agent ID",
                        value: record.destinationAgentId,
                        code: true,
                      },
                    ]}
                  />
                  <OptionalFacts
                    title="Additional correlation"
                    facts={[
                      {
                        label: "Mediation item ID",
                        value: record.mediationItemId,
                        code: true,
                      },
                      {
                        label: "Episode URN",
                        value: record.episodeUrn,
                        code: true,
                      },
                    ]}
                  />
                </SectionCard>
                <SectionCard title="Mediation result" icon={ShieldCheck}>
                  <FactList
                    facts={[
                      { label: "Protocol", value: record.protocol },
                      { label: "Route", value: record.route, code: true },
                      { label: "Item kind", value: record.itemKind },
                      {
                        label: "Operating model",
                        value: record.operatingModel,
                      },
                      {
                        label: "Returned disposition",
                        value: isResponseObservation(record)
                          ? "Not a decision"
                          : readableEnum(record.returnedDisposition),
                      },
                      {
                        label: "Applied outcome",
                        value:
                          endpointObservation && !hasAppliedOutcome(record)
                            ? "Execution not observed"
                            : readableEnum(record.appliedOutcome),
                      },
                      {
                        label: "Upstream invocation",
                        value:
                          endpointObservation && !hasAppliedOutcome(record)
                            ? "Not observed"
                            : readableEnum(record.upstreamInvocation),
                      },
                    ]}
                  />
                  <OptionalFacts
                    title="Decision context"
                    facts={[
                      {
                        label: "Disposition reason",
                        value: record.dispositionReason,
                      },
                      {
                        label: "Deciding CF identity",
                        value: record.decidingCfIdentity,
                        code: true,
                      },
                      {
                        label: "Degradation reason",
                        value: record.degradationReason,
                      },
                    ]}
                  />
                </SectionCard>
              </TabsContent>

              <TabsContent value="captures" className="space-y-4">
                {middleware ? (
                  <CapturedFormCard
                    title={
                      middlewareResponse
                        ? "OpenShell response capture"
                        : "Observed request capture"
                    }
                    form={
                      middlewareResponse
                        ? middlewareResponse.responseForm
                        : record.submittedForm
                    }
                  />
                ) : endpointObservation ? (
                  record.responseObservation ? (
                    <CapturedFormCard
                      title="Sender response capture"
                      form={record.responseObservation.responseForm}
                    />
                  ) : (
                    <p className="text-sm text-muted-foreground">
                      Metadata-only authorization. No request content retained.
                    </p>
                  )
                ) : (
                  <>
                    <div className="rounded-md border border-cyan-500/20 bg-cyan-500/5 px-3 py-2 text-sm text-muted-foreground">
                      {record.appliedOutcome === "APPLIED_OUTCOME_BLOCKED"
                        ? "Blocked: no message was forwarded upstream."
                        : record.appliedOutcome === "APPLIED_OUTCOME_ALLOWED"
                          ? "Allowed: the original message was forwarded. The current audit contract has no separate applied-form field for an unchanged allow."
                          : "Outcome and upstream state are shown separately because a returned disposition does not prove forwarding."}{" "}
                      The observed capture below is not the reference-only
                      request sent to CF.
                    </div>
                    <div
                      className={cn(
                        "grid gap-4",
                        record.modifiedForm && "lg:grid-cols-2",
                      )}
                    >
                      <CapturedFormCard
                        title="Observed capture"
                        form={record.submittedForm}
                      />
                      {record.modifiedForm && (
                        <CapturedFormCard
                          title="Modified form"
                          form={record.modifiedForm}
                        />
                      )}
                    </div>
                    {!record.modifiedForm && (
                      <EmptyForm
                        title="Modified form"
                        message="No modified form recorded."
                      />
                    )}
                    {record.injectedForms?.length ? (
                      <div className="space-y-4">
                        {record.injectedForms.map((form, index) => (
                          <CapturedFormCard
                            key={index}
                            title={`Injected form ${index + 1}`}
                            form={form}
                          />
                        ))}
                      </div>
                    ) : (
                      <EmptyForm
                        title="Injected forms"
                        message="No injected forms recorded."
                      />
                    )}
                  </>
                )}
              </TabsContent>

              <TabsContent value="metadata">
                <SectionCard
                  title="Registered metadata"
                  icon={GitBranch}
                  subtitle={`${Object.keys(record.extra || {}).length} ${Object.keys(record.extra || {}).length === 1 ? "entry" : "entries"}`}
                >
                  {Object.keys(record.extra || {}).length ? (
                    <div className="max-w-full overflow-x-auto">
                      <FactList
                        className="sm:min-w-[780px]"
                        facts={Object.entries(record.extra || {}).map(
                          ([key, value]) => ({
                            label: key,
                            value,
                            code: true,
                            rawLabel: true,
                          }),
                        )}
                      />
                    </div>
                  ) : (
                    <p className="text-sm text-muted-foreground">
                      No extra metadata recorded.
                    </p>
                  )}
                </SectionCard>
              </TabsContent>
            </Tabs>
          </div>
        )}
      </ApiStateHandler>
    </div>
  );
}
