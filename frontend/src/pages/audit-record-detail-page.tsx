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
import { Link, useLocation, useParams } from "react-router-dom";
import { toast } from "sonner";
import type { V1CapturedForm } from "@/api/generated/proxy/audit_service.api";
import { ApiStateHandler } from "@/components/api-state-handler";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { useAuditRecord } from "@/queries/audit";
import { PATHS, auditRecordPath } from "@/router/paths";
import {
  enumLabel,
  formatTimestamp,
  observationLabel,
} from "@/types/api/audit";

type AuditDetailTab = "record" | "captures" | "metadata";

function SectionCard({
  title,
  icon: Icon,
  subtitle,
  actions,
  children,
}: {
  title: string;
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

function FactRow({
  label,
  value,
  code = false,
}: {
  label: string;
  value?: string | number | boolean;
  code?: boolean;
}) {
  const display = value === undefined || value === "" ? "-" : String(value);

  return (
    <div className="grid gap-1 px-3 py-2 text-sm sm:grid-cols-[150px_1fr] sm:gap-3">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd
        className={cn(
          "break-all text-xs text-foreground/80",
          code && "font-mono",
        )}
        title={display}
      >
        {display}
      </dd>
    </div>
  );
}

function FactList({
  facts,
}: {
  facts: Array<{
    label: string;
    value?: string | number | boolean;
    code?: boolean;
  }>;
}) {
  return (
    <dl className="divide-y overflow-hidden rounded-md border bg-muted/10">
      {facts.map((fact) => (
        <FactRow key={fact.label} {...fact} />
      ))}
    </dl>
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
    <div className="min-w-0 bg-card/40 px-3 py-2.5">
      <div className="flex items-center gap-1.5 text-[10px] font-bold uppercase tracking-widest text-muted-foreground">
        <Icon className="h-3.5 w-3.5" />
        {label}
      </div>
      <div className="mt-2 min-h-5 text-sm font-medium">{children}</div>
    </div>
  );
}

function outcomeStyle(outcome?: string) {
  if (outcome === "APPLIED_OUTCOME_ALLOWED") {
    return "border-emerald-500/30 bg-emerald-500/10 text-emerald-200";
  }
  if (outcome === "APPLIED_OUTCOME_BLOCKED") {
    return "border-red-500/40 bg-red-500/10 text-red-200";
  }
  return "border-yellow-500/40 bg-yellow-500/10 text-yellow-200";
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
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>
          Bounded, possibly redacted evidence retained by the proxy
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {!form ? (
          <p className="text-sm text-muted-foreground">No form recorded.</p>
        ) : (
          <>
            <FactList
              facts={[
                { label: "Content type", value: form.contentType },
                {
                  label: "Original body bytes",
                  value: form.originalBodyBytes,
                },
                { label: "Redacted", value: form.redacted ? "Yes" : "No" },
                { label: "Truncated", value: form.truncated ? "Yes" : "No" },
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
            {text !== null ? (
              <div>
                <p className="mb-2 text-xs text-muted-foreground">
                  Retained body
                </p>
                <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-all rounded-md border border-border bg-[#050c18] p-4 font-mono text-xs">
                  {text}
                </pre>
              </div>
            ) : typeof form.body === "string" && form.body !== "" ? (
              <div>
                <p className="mb-2 text-xs text-muted-foreground">
                  Retained body (base64; not valid UTF-8)
                </p>
                <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-all rounded-md border border-border bg-[#050c18] p-4 font-mono text-xs">
                  {form.body}
                </pre>
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">
                No UTF-8 body is available to display. Empty bytes may mean
                capture was omitted or redacted.
              </p>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

export function AuditRecordDetailPage() {
  const { auditRecordId } = useParams();
  const location = useLocation();
  const returnTo =
    typeof location.state?.returnTo === "string" &&
    location.state.returnTo.startsWith(PATHS.auditRecords)
      ? location.state.returnTo
      : PATHS.auditRecords;
  const recordQuery = useAuditRecord(auditRecordId);
  const record = recordQuery.data;
  const authorization =
    record?.authorization || record?.responseObservation?.authorization;
  const endpointObservation = Boolean(authorization);
  const [activeTab, setActiveTab] = useState<AuditDetailTab>("record");
  const notFound =
    (recordQuery.error as (Error & { status?: number }) | null)?.status === 404;

  if (notFound) {
    return (
      <div className="mx-auto max-w-2xl space-y-4 py-16">
        <p className="font-mono text-xs text-cyan-300">AUDIT RECORD / 404</p>
        <h1 className="text-2xl font-bold">Record not found</h1>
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
          Audit records
        </Link>
        <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/50" />
        <span className="font-medium text-foreground" title={auditRecordId}>
          {compactAuditRecordId(auditRecordId)}
        </span>
      </nav>
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">Audit Record Details</h1>
        <p className="text-muted-foreground">
          Enforcement evidence and mediation effects recorded for one proxy
          operation.
        </p>
      </div>
      <ApiStateHandler
        isLoading={recordQuery.isPending}
        isError={recordQuery.isError}
        error={recordQuery.error}
        errorTitle="Record unavailable"
        onRetry={() => void recordQuery.refetch()}
      >
        {record && (
          <div className="space-y-4">
            <SectionCard
              title={`Audit record ${compactAuditRecordId(record.auditRecordId)}`}
              icon={Route}
              subtitle={`${observationLabel(record)} | ${formatTimestamp(record.recordedAt)}`}
              actions={
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label="Refresh audit record"
                      onClick={() => {
                        void recordQuery.refetch();
                        toast.success("Audit record refreshed");
                      }}
                    >
                      <RefreshCw className="h-3.5 w-3.5" />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>Refresh audit record</TooltipContent>
                </Tooltip>
              }
            >
              <div className="space-y-4">
                <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:items-center">
                  <div className="min-w-0 rounded-md border border-cyan-500/30 bg-cyan-500/10 px-3 py-2.5">
                    <p className="text-[10px] font-bold uppercase tracking-widest text-cyan-200/70">
                      Source agent
                    </p>
                    <p className="mt-1 break-all font-mono text-sm font-medium text-cyan-100">
                      {record.sourceAgentId || "Unknown source"}
                    </p>
                  </div>
                  <ArrowRight className="mx-auto h-5 w-5 rotate-90 text-muted-foreground sm:rotate-0" />
                  <div className="min-w-0 rounded-md border border-violet-500/30 bg-violet-500/10 px-3 py-2.5">
                    <p className="text-[10px] font-bold uppercase tracking-widest text-violet-200/70">
                      Destination agent
                    </p>
                    <p className="mt-1 break-all font-mono text-sm font-medium text-violet-100">
                      {record.destinationAgentId || "Unknown destination"}
                    </p>
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-1">
                  <Badge variant="outline" className="font-mono text-xs">
                    {record.protocol || "Unknown protocol"}
                  </Badge>
                  <p className="break-all font-mono text-xs text-muted-foreground">
                    {record.route || "Route not recorded"}
                  </p>
                </div>
                <div className="grid gap-px overflow-hidden rounded-md border bg-border md:grid-cols-2 xl:grid-cols-4">
                  <MetricTile label="CF disposition" icon={ShieldCheck}>
                    <span className="capitalize">
                      {record.responseObservation
                        ? "Not a decision"
                        : enumLabel(record.returnedDisposition)}
                    </span>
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
                    <Badge
                      variant="outline"
                      className={cn(
                        "capitalize",
                        outcomeStyle(record.appliedOutcome),
                      )}
                    >
                      {endpointObservation
                        ? "Execution not observed"
                        : enumLabel(record.appliedOutcome)}
                    </Badge>
                  </MetricTile>
                  <MetricTile label="Upstream" icon={GitBranch}>
                    <span className="capitalize">
                      {endpointObservation
                        ? "Not observed"
                        : enumLabel(record.upstreamInvocation)}
                    </span>
                  </MetricTile>
                  <MetricTile label="Trace" icon={GitBranch}>
                    <p
                      className="truncate font-mono text-xs"
                      title={record.traceId}
                    >
                      {record.traceId || "-"}
                    </p>
                  </MetricTile>
                </div>
              </div>
            </SectionCard>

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
                        record.responseObservation?.latencyMs ||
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
              onValueChange={(value) => setActiveTab(value as AuditDetailTab)}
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

              {activeTab === "record" && (
                <div className="grid gap-4 lg:grid-cols-2">
                  <SectionCard
                    title="Identity and correlation"
                    icon={GitBranch}
                  >
                    <FactList
                      facts={[
                        {
                          label: "Audit record ID",
                          value: record.auditRecordId,
                          code: true,
                        },
                        {
                          label: "Recorded at",
                          value: formatTimestamp(record.recordedAt),
                        },
                        {
                          label: "Trace ID",
                          value: record.traceId,
                          code: true,
                        },
                        {
                          label: "Activity span ID",
                          value: record.spanId || "Not available",
                          code: true,
                        },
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
                          value: enumLabel(record.returnedDisposition),
                        },
                        {
                          label: "Applied outcome",
                          value: endpointObservation
                            ? "Execution not observed"
                            : enumLabel(record.appliedOutcome),
                        },
                        {
                          label: "Upstream invocation",
                          value: endpointObservation
                            ? "Not observed"
                            : enumLabel(record.upstreamInvocation),
                        },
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
                </div>
              )}

              {activeTab === "captures" &&
                endpointObservation &&
                (record.responseObservation ? (
                  <CapturedFormCard
                    title="Sender response capture"
                    form={record.responseObservation.responseForm}
                  />
                ) : (
                  <p className="text-sm text-muted-foreground">
                    Metadata-only authorization. No request content retained.
                  </p>
                ))}
              {activeTab === "captures" && !endpointObservation && (
                <div className="space-y-4">
                  <div className="rounded-md border border-cyan-500/20 bg-cyan-500/5 px-3 py-2 text-sm text-muted-foreground">
                    {record.appliedOutcome === "APPLIED_OUTCOME_BLOCKED"
                      ? "Blocked: no message was forwarded upstream."
                      : record.appliedOutcome === "APPLIED_OUTCOME_ALLOWED"
                        ? "Allowed: the original message was forwarded. The current audit contract has no separate applied-form field for an unchanged allow."
                        : "Outcome and upstream state are shown separately because a returned disposition does not prove forwarding."}{" "}
                    The observed capture below is not the reference-only request
                    sent to CF.
                  </div>
                  <div className="grid gap-4 lg:grid-cols-2">
                    <CapturedFormCard
                      title="Observed capture"
                      form={record.submittedForm}
                    />
                    <CapturedFormCard
                      title="Modified form"
                      form={record.modifiedForm}
                    />
                  </div>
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
                    <SectionCard title="Injected forms" icon={FileText}>
                      <p className="text-sm text-muted-foreground">
                        No injected forms recorded.
                      </p>
                    </SectionCard>
                  )}
                </div>
              )}

              {activeTab === "metadata" && (
                <SectionCard
                  title="Registered metadata"
                  icon={GitBranch}
                  subtitle="Extra metadata retained with this record"
                >
                  {Object.keys(record.extra || {}).length ? (
                    <FactList
                      facts={Object.entries(record.extra || {}).map(
                        ([key, value]) => ({
                          label: key,
                          value,
                          code: true,
                        }),
                      )}
                    />
                  ) : (
                    <p className="text-sm text-muted-foreground">
                      No extra metadata recorded.
                    </p>
                  )}
                </SectionCard>
              )}
            </Tabs>
          </div>
        )}
      </ApiStateHandler>
    </div>
  );
}
