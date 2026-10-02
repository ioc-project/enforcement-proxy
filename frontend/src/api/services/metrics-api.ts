import * as MetricsClient from "@/api/generated/proxy/metrics_service.api";
import { API_BASE_URL, apiError } from "@/lib/api";

export const MetricsAPI = new MetricsClient.Api<unknown>({
  baseURL: API_BASE_URL,
});
MetricsAPI.instance.interceptors.response.use(
  (response) => response,
  (error) => Promise.reject(apiError(error)),
);

export const metricsService = { get: MetricsAPI.v1.metricsServiceGetMetrics };
