import { useQuery } from "@tanstack/react-query";
import { metricsService } from "@/api/services/metrics-api";
import { normalizeMetrics } from "@/types/api/metrics";
import { pollingInterval, POLLING_RETRY_COUNT } from "@/queries/polling";

export type MetricsWindow = "1h" | "12h" | "24h" | "3d" | "7d";

export function useMetrics(window: MetricsWindow) {
  const query = useQuery({
    queryKey: ["metrics", window],
    queryFn: async () =>
      normalizeMetrics((await metricsService.get({ window })).data),
    retry: POLLING_RETRY_COUNT,
    retryDelay: 500,
    refetchInterval: pollingInterval(15_000),
    refetchOnWindowFocus: false,
    placeholderData: (previous) => previous,
  });
  return {
    ...query,
    pollingPaused: query.isError && query.fetchStatus === "idle",
  };
}
