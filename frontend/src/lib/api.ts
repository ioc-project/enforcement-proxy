const DEFAULT_API_BASE_URL = "http://127.0.0.1:8082";

export const API_BASE_URL = (
  window.__IOC_ENFORCEMENT_CONFIG__?.apiBaseUrl?.trim() ||
  import.meta.env.VITE_API_BASE_URL?.trim() ||
  DEFAULT_API_BASE_URL
).replace(/\/$/, "");

export function apiError(error: unknown): Error {
  const response = (
    error as {
      response?: {
        status?: number;
        data?: { message?: string; detail?: string };
      };
    }
  )?.response;
  const message = response?.data?.message || response?.data?.detail;
  const result = new Error(
    message ||
      (error instanceof Error
        ? error.message
        : "The controller API did not respond."),
  ) as Error & { status?: number };
  result.status = response?.status;
  return result;
}
