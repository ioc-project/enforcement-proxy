/* eslint-disable */
/* tslint:disable */
// @ts-nocheck
/*
 * ---------------------------------------------------------------
 * ## THIS FILE WAS GENERATED VIA SWAGGER-TYPESCRIPT-API        ##
 * ##                                                           ##
 * ## AUTHOR: acacode                                           ##
 * ## SOURCE: https://github.com/acacode/swagger-typescript-api ##
 * ---------------------------------------------------------------
 */

/** @default "UPSTREAM_INVOCATION_STATE_UNSPECIFIED" */
export enum V1UpstreamInvocationState {
  UPSTREAM_INVOCATION_STATE_UNSPECIFIED = "UPSTREAM_INVOCATION_STATE_UNSPECIFIED",
  UPSTREAM_INVOCATION_STATE_NOT_CALLED = "UPSTREAM_INVOCATION_STATE_NOT_CALLED",
  UPSTREAM_INVOCATION_STATE_ATTEMPTED = "UPSTREAM_INVOCATION_STATE_ATTEMPTED",
  UPSTREAM_INVOCATION_STATE_COMPLETED = "UPSTREAM_INVOCATION_STATE_COMPLETED",
}

/** @default "DISPOSITION_ACTION_UNSPECIFIED" */
export enum V1DispositionAction {
  DISPOSITION_ACTION_UNSPECIFIED = "DISPOSITION_ACTION_UNSPECIFIED",
  DISPOSITION_ACTION_ALLOW = "DISPOSITION_ACTION_ALLOW",
  DISPOSITION_ACTION_BLOCK = "DISPOSITION_ACTION_BLOCK",
  DISPOSITION_ACTION_MODIFY = "DISPOSITION_ACTION_MODIFY",
  DISPOSITION_ACTION_INJECT = "DISPOSITION_ACTION_INJECT",
}

/** @default "APPLIED_OUTCOME_UNSPECIFIED" */
export enum V1AppliedOutcome {
  APPLIED_OUTCOME_UNSPECIFIED = "APPLIED_OUTCOME_UNSPECIFIED",
  APPLIED_OUTCOME_ALLOWED = "APPLIED_OUTCOME_ALLOWED",
  APPLIED_OUTCOME_BLOCKED = "APPLIED_OUTCOME_BLOCKED",
  APPLIED_OUTCOME_DEGRADED = "APPLIED_OUTCOME_DEGRADED",
  APPLIED_OUTCOME_UNSUPPORTED = "APPLIED_OUTCOME_UNSUPPORTED",
}

export interface ProtobufAny {
  "@type"?: string;
  [key: string]: any;
}

export interface RpcStatus {
  /** @format int32 */
  code?: number;
  message?: string;
  details?: ProtobufAny[];
}

export interface V1AuditFilterOption {
  value?: string;
  /** @format int64 */
  count?: string;
}

/** A connection is an observed mediation pair, not proof of delivery or causality. */
export interface V1AuditFlowConnection {
  sourceAgentId?: string;
  destinationAgentId?: string;
  protocol?: string;
  route?: string;
  /** @format int64 */
  recordCount?: string;
  outcomes?: V1AuditFlowOutcomeCounts;
  /** @format int64 */
  upstreamNotCalled?: string;
  /** @format int64 */
  upstreamAttempted?: string;
  /** @format int64 */
  upstreamCompleted?: string;
  /** @format int64 */
  upstreamUnspecified?: string;
}

export interface V1AuditFlowOutcomeCounts {
  /** @format int64 */
  allowed?: string;
  /** @format int64 */
  blocked?: string;
  /** @format int64 */
  degraded?: string;
  /** @format int64 */
  unsupported?: string;
  /** @format int64 */
  unspecified?: string;
}

/**
 * All selectors match whole flows. Summary counts include every record in a
 * matching flow, even when only one member matches a selector. Bodies excluded.
 */
export interface V1AuditFlowSelection {
  search?: string;
  sourceAgentId?: string;
  destinationAgentId?: string;
  protocol?: string;
  masId?: string;
  outcome?: V1AppliedOutcome;
  disposition?: V1DispositionAction;
  unspecifiedDispositionOnly?: boolean;
  unspecifiedOutcomeOnly?: boolean;
}

export interface V1AuditFlowSummary {
  traceId?: string;
  /**
   * First/last recorded_at are observation bounds, not span duration or completion.
   * @format date-time
   */
  firstRecordedAt?: string;
  /** @format date-time */
  lastRecordedAt?: string;
  /** @format int64 */
  recordCount?: string;
  /**
   * Distinct nonempty span IDs; multiple records may share an activity pair.
   * @format int64
   */
  spanCount?: string;
  agentIds?: string[];
  protocols?: string[];
  masIds?: string[];
  firstSourceAgentId?: string;
  firstDestinationAgentId?: string;
  firstRoute?: string;
  firstProtocol?: string;
  outcomes?: V1AuditFlowOutcomeCounts;
  /** Distinct nonempty endpoints across all records, sorted within each role. */
  sourceAgentIds?: string[];
  destinationAgentIds?: string[];
}

export interface V1AuditFlowTotals {
  /** @format int64 */
  flowCount?: string;
  /** @format int64 */
  recordCount?: string;
  /** @format int64 */
  blockedFlowCount?: string;
  /** @format int64 */
  degradedFlowCount?: string;
}

/** AuditRecord is the canonical proxy-local evidence record for one mediated item. */
export interface V1AuditRecord {
  auditRecordId?: string;
  /** @format date-time */
  recordedAt?: string;
  traceId?: string;
  mediationItemId?: string;
  episodeUrn?: string;
  masId?: string;
  sourceAgentId?: string;
  destinationAgentId?: string;
  protocol?: string;
  route?: string;
  itemKind?: string;
  operatingModel?: string;
  submittedForm?: V1CapturedForm;
  returnedDisposition?: V1DispositionAction;
  appliedOutcome?: V1AppliedOutcome;
  dispositionReason?: string;
  decidingCfIdentity?: string;
  degradationReason?: string;
  upstreamInvocation?: V1UpstreamInvocationState;
  /** Reserved, optional extension slots. Current CF replies carry no content contract. */
  modifiedForm?: V1CapturedForm;
  injectedForms?: V1CapturedForm[];
  /**
   * Registered enforcement metadata submitted for this mediated item, retained
   * as proxy-local evidence (for example SLIM addressing).
   */
  extra?: Record<string, string>;
  /**
   * Protected activity span submitted to CF, paired with trace_id. Empty for
   * historical writers or when no activity reference was available.
   */
  spanId?: string;
  /** A completed sender authorization, not proof that transport or execution ran. */
  authorization?: V1AuthorizationContext;
  /**
   * What the trusted sender observed after an authorized A2A dispatch.
   * A transport reply does not attest successful remote business execution.
   */
  responseObservation?: V1ResponseObservation;
  /**
   * Request authorization only. The top-level submitted_form may retain bounded,
   * redacted observed request content; applied/upstream states stay unspecified.
   */
  middlewareAuthorization?: V1MiddlewareAuthorization;
  /**
   * Supervisor response evidence, not a second CF decision or receiver claim.
   * Captures belong only here; top-level disposition/applied/upstream stay unspecified.
   */
  middlewareResponseObservation?: V1MiddlewareResponseObservation;
  /** Publication evidence is proxy-local, never CF enforcement metadata. */
  boundaryEvidence?: Record<string, string>;
}

/** A completed sender authorization, not proof that transport or execution ran. */
export interface V1AuthorizationContext {
  evaluationId?: string;
  messageId?: string;
  sendTraceId?: string;
  sendSpanId?: string;
  /** @format int64 */
  latencyMs?: string;
}

export interface V1CapturedForm {
  contentType?: string;
  /** @format byte */
  body?: Blob;
  truncated?: boolean;
  redacted?: boolean;
  /** @format int64 */
  originalBodyBytes?: string;
  /**
   * Required for each form injected by the Cognition Fabric. These fields
   * identify the fabric actor and carry its provenance assertion.
   */
  fabricOriginId?: string;
  fabricOriginAttestation?: string;
}

export interface V1GetAuditFlowDetailResponse {
  summary?: V1AuditFlowSummary;
  connections?: V1AuditFlowConnection[];
}

export interface V1ListAuditFlowFiltersResponse {
  sourceAgents?: V1AuditFilterOption[];
  destinationAgents?: V1AuditFilterOption[];
  protocols?: V1AuditFilterOption[];
  masIds?: V1AuditFilterOption[];
  outcomes?: V1AuditFilterOption[];
  dispositions?: V1AuditFilterOption[];
  totals?: V1AuditFlowTotals;
}

export interface V1ListAuditFlowRecordsResponse {
  records?: V1AuditRecord[];
  /** @format int64 */
  totalSize?: string;
  nextPageToken?: string;
}

export interface V1ListAuditFlowsResponse {
  flows?: V1AuditFlowSummary[];
  /** @format int64 */
  totalSize?: string;
  nextPageToken?: string;
}

/**
 * Request authorization only. The top-level submitted_form may retain bounded,
 * redacted observed request content; applied/upstream states stay unspecified.
 */
export interface V1MiddlewareAuthorization {
  /**
   * OpenShell supervisor request identity and observed HTTP target. These are
   * correlation fields, not proof of forwarding or receiver execution.
   */
  context?: V1MiddlewareContext;
  /** @format int64 */
  latencyMs?: string;
}

/**
 * OpenShell supervisor request identity and observed HTTP target. These are
 * correlation fields, not proof of forwarding or receiver execution.
 */
export interface V1MiddlewareContext {
  evaluationId?: string;
  requestId?: string;
  gatewayId?: string;
  sandboxId?: string;
  method?: string;
  scheme?: string;
  host?: string;
  path?: string;
  /** @format int64 */
  port?: number;
}

/**
 * Supervisor response evidence, not a second CF decision or receiver claim.
 * Captures belong only here; top-level disposition/applied/upstream stay unspecified.
 */
export interface V1MiddlewareResponseObservation {
  /**
   * OpenShell supervisor request identity and observed HTTP target. These are
   * correlation fields, not proof of forwarding or receiver execution.
   */
  context?: V1MiddlewareContext;
  authorizationRecordId?: string;
  /** @format date-time */
  startedAt?: string;
  /** @format date-time */
  completedAt?: string;
  /** @format int64 */
  latencyMs?: string;
  /** @format int64 */
  statusCode?: number;
  terminal?: string;
  bodyObserved?: boolean;
  streamComplete?: boolean;
  responseForm?: V1CapturedForm;
}

/**
 * What the trusted sender observed after an authorized A2A dispatch.
 * A transport reply does not attest successful remote business execution.
 */
export interface V1ResponseObservation {
  authorizationRecordId?: string;
  /** A completed sender authorization, not proof that transport or execution ran. */
  authorization?: V1AuthorizationContext;
  /** @format date-time */
  startedAt?: string;
  /** @format date-time */
  completedAt?: string;
  responseForm?: V1CapturedForm;
  errorCode?: string;
  /** @format int64 */
  latencyMs?: string;
}

import type {
  AxiosInstance,
  AxiosRequestConfig,
  AxiosResponse,
  HeadersDefaults,
  ResponseType,
} from "axios";
import axios from "axios";

export type QueryParamsType = Record<string | number, any>;

export interface FullRequestParams extends Omit<
  AxiosRequestConfig,
  "data" | "params" | "url" | "responseType"
> {
  /** set parameter to `true` for call `securityWorker` for this request */
  secure?: boolean;
  /** request path */
  path: string;
  /** content type of request body */
  type?: ContentType;
  /** query params */
  query?: QueryParamsType;
  /** format of response (i.e. response.json() -> format: "json") */
  format?: ResponseType;
  /** request body */
  body?: unknown;
}

export type RequestParams = Omit<
  FullRequestParams,
  "body" | "method" | "query" | "path"
>;

export interface ApiConfig<SecurityDataType = unknown> extends Omit<
  AxiosRequestConfig,
  "data" | "cancelToken"
> {
  securityWorker?: (
    securityData: SecurityDataType | null,
  ) => Promise<AxiosRequestConfig | void> | AxiosRequestConfig | void;
  secure?: boolean;
  format?: ResponseType;
}

export enum ContentType {
  Json = "application/json",
  JsonApi = "application/vnd.api+json",
  FormData = "multipart/form-data",
  UrlEncoded = "application/x-www-form-urlencoded",
  Text = "text/plain",
}

export class HttpClient<SecurityDataType = unknown> {
  public instance: AxiosInstance;
  private securityData: SecurityDataType | null = null;
  private securityWorker?: ApiConfig<SecurityDataType>["securityWorker"];
  private secure?: boolean;
  private format?: ResponseType;

  constructor({
    securityWorker,
    secure,
    format,
    ...axiosConfig
  }: ApiConfig<SecurityDataType> = {}) {
    this.instance = axios.create({
      ...axiosConfig,
      baseURL: axiosConfig.baseURL || "",
    });
    this.secure = secure;
    this.format = format;
    this.securityWorker = securityWorker;
  }

  public setSecurityData = (data: SecurityDataType | null) => {
    this.securityData = data;
  };

  protected mergeRequestParams(
    params1: AxiosRequestConfig,
    params2?: AxiosRequestConfig,
  ): AxiosRequestConfig {
    const method = params1.method || (params2 && params2.method);

    return {
      ...this.instance.defaults,
      ...params1,
      ...(params2 || {}),
      headers: {
        ...((method &&
          this.instance.defaults.headers[
            method.toLowerCase() as keyof HeadersDefaults
          ]) ||
          {}),
        ...(params1.headers || {}),
        ...((params2 && params2.headers) || {}),
      },
    };
  }

  protected stringifyFormItem(formItem: unknown) {
    if (typeof formItem === "object" && formItem !== null) {
      return JSON.stringify(formItem);
    } else {
      return `${formItem}`;
    }
  }

  protected createFormData(input: Record<string, unknown>): FormData {
    if (input instanceof FormData) {
      return input;
    }
    return Object.keys(input || {}).reduce((formData, key) => {
      const property = input[key];
      const propertyContent: any[] =
        property instanceof Array ? property : [property];

      for (const formItem of propertyContent) {
        const isFileType = formItem instanceof Blob || formItem instanceof File;
        formData.append(
          key,
          isFileType ? formItem : this.stringifyFormItem(formItem),
        );
      }

      return formData;
    }, new FormData());
  }

  public request = async <T = any, _E = any>({
    secure,
    path,
    type,
    query,
    format,
    body,
    ...params
  }: FullRequestParams): Promise<AxiosResponse<T>> => {
    const secureParams =
      ((typeof secure === "boolean" ? secure : this.secure) &&
        this.securityWorker &&
        (await this.securityWorker(this.securityData))) ||
      {};
    const requestParams = this.mergeRequestParams(params, secureParams);
    const responseFormat = format || this.format || undefined;

    if (
      type === ContentType.FormData &&
      body &&
      body !== null &&
      typeof body === "object"
    ) {
      body = this.createFormData(body as Record<string, unknown>);
    }

    if (
      type === ContentType.Text &&
      body &&
      body !== null &&
      typeof body !== "string"
    ) {
      body = JSON.stringify(body);
    }

    return this.instance.request({
      ...requestParams,
      headers: {
        ...(requestParams.headers || {}),
        ...(type ? { "Content-Type": type } : {}),
      },
      params: query,
      responseType: responseFormat,
      data: body,
      url: path,
    });
  };
}

/**
 * @title ioc/proxy/v1/audit_flow_service.proto
 * @version version not set
 */
export class Api<
  SecurityDataType extends unknown,
> extends HttpClient<SecurityDataType> {
  v1 = {
    /**
     * No description
     *
     * @tags AuditFlowService
     * @name AuditFlowServiceListAuditFlows
     * @request GET:/v1/audit-flows
     */
    auditFlowServiceListAuditFlows: (
      query?: {
        /** @format int32 */
        pageSize?: number;
        pageToken?: string;
        "selection.search"?: string;
        "selection.sourceAgentId"?: string;
        "selection.destinationAgentId"?: string;
        "selection.protocol"?: string;
        "selection.masId"?: string;
        /** @default "APPLIED_OUTCOME_UNSPECIFIED" */
        "selection.outcome"?:
          | "APPLIED_OUTCOME_UNSPECIFIED"
          | "APPLIED_OUTCOME_ALLOWED"
          | "APPLIED_OUTCOME_BLOCKED"
          | "APPLIED_OUTCOME_DEGRADED"
          | "APPLIED_OUTCOME_UNSUPPORTED";
        /** @default "DISPOSITION_ACTION_UNSPECIFIED" */
        "selection.disposition"?:
          | "DISPOSITION_ACTION_UNSPECIFIED"
          | "DISPOSITION_ACTION_ALLOW"
          | "DISPOSITION_ACTION_BLOCK"
          | "DISPOSITION_ACTION_MODIFY"
          | "DISPOSITION_ACTION_INJECT";
        "selection.unspecifiedDispositionOnly"?: boolean;
        "selection.unspecifiedOutcomeOnly"?: boolean;
      },
      params: RequestParams = {},
    ) =>
      this.request<V1ListAuditFlowsResponse, RpcStatus>({
        path: `/v1/audit-flows`,
        method: "GET",
        query: query,
        format: "json",
        ...params,
      }),

    /**
     * No description
     *
     * @tags AuditFlowService
     * @name AuditFlowServiceListAuditFlowFilters
     * @request GET:/v1/audit-flows/filters
     */
    auditFlowServiceListAuditFlowFilters: (
      query?: {
        "selection.search"?: string;
        "selection.sourceAgentId"?: string;
        "selection.destinationAgentId"?: string;
        "selection.protocol"?: string;
        "selection.masId"?: string;
        /** @default "APPLIED_OUTCOME_UNSPECIFIED" */
        "selection.outcome"?:
          | "APPLIED_OUTCOME_UNSPECIFIED"
          | "APPLIED_OUTCOME_ALLOWED"
          | "APPLIED_OUTCOME_BLOCKED"
          | "APPLIED_OUTCOME_DEGRADED"
          | "APPLIED_OUTCOME_UNSUPPORTED";
        /** @default "DISPOSITION_ACTION_UNSPECIFIED" */
        "selection.disposition"?:
          | "DISPOSITION_ACTION_UNSPECIFIED"
          | "DISPOSITION_ACTION_ALLOW"
          | "DISPOSITION_ACTION_BLOCK"
          | "DISPOSITION_ACTION_MODIFY"
          | "DISPOSITION_ACTION_INJECT";
        "selection.unspecifiedDispositionOnly"?: boolean;
        "selection.unspecifiedOutcomeOnly"?: boolean;
      },
      params: RequestParams = {},
    ) =>
      this.request<V1ListAuditFlowFiltersResponse, RpcStatus>({
        path: `/v1/audit-flows/filters`,
        method: "GET",
        query: query,
        format: "json",
        ...params,
      }),

    /**
     * No description
     *
     * @tags AuditFlowService
     * @name AuditFlowServiceListAuditFlowRecords
     * @request GET:/v1/audit-flows/{traceId}/audit-records
     */
    auditFlowServiceListAuditFlowRecords: (
      traceId: string,
      query?: {
        /** @format int32 */
        pageSize?: number;
        pageToken?: string;
      },
      params: RequestParams = {},
    ) =>
      this.request<V1ListAuditFlowRecordsResponse, RpcStatus>({
        path: `/v1/audit-flows/${traceId}/audit-records`,
        method: "GET",
        query: query,
        format: "json",
        ...params,
      }),

    /**
     * No description
     *
     * @tags AuditFlowService
     * @name AuditFlowServiceGetAuditFlowDetail
     * @request GET:/v1/audit-flows/{traceId}/detail
     */
    auditFlowServiceGetAuditFlowDetail: (
      traceId: string,
      params: RequestParams = {},
    ) =>
      this.request<V1GetAuditFlowDetailResponse, RpcStatus>({
        path: `/v1/audit-flows/${traceId}/detail`,
        method: "GET",
        format: "json",
        ...params,
      }),
  };
}
