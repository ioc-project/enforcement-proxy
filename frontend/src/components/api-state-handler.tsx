/**
 * Copyright 2026 Cisco Systems, Inc. and its affiliates
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import type { ReactNode } from "react";
import { AlertCircle, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

interface ApiStateHandlerProps {
  isLoading?: boolean;
  isError?: boolean;
  error?: Error | null;
  isEmpty?: boolean;
  loadingRows?: number;
  errorTitle?: string;
  errorMessage?: string;
  emptyMessage?: string;
  onRetry?: () => void;
  isRetrying?: boolean;
  retryLabel?: string;
  children: ReactNode;
}

export function ApiStateHandler({
  isLoading = false,
  isError = false,
  error = null,
  isEmpty = false,
  loadingRows = 5,
  errorTitle = "Error",
  errorMessage,
  emptyMessage = "No data available",
  onRetry,
  isRetrying = false,
  retryLabel = "Try Again",
  children,
}: ApiStateHandlerProps) {
  if (isLoading) {
    return (
      <div className="space-y-3">
        {Array.from({ length: loadingRows }).map((_, index) => (
          <Skeleton key={index} className="h-12 w-full" />
        ))}
      </div>
    );
  }

  if (isError) {
    const displayMessage =
      errorMessage || error?.message || "The proxy API did not respond.";

    return (
      <div
        className="flex items-center justify-center"
        data-testid="api-error-state"
      >
        <div className="w-full rounded-lg border border-destructive/50 bg-transparent">
          <div className="flex flex-col items-center gap-4 p-6 text-center">
            <div className="rounded-full bg-destructive/10 p-3">
              <AlertCircle className="h-6 w-6 text-destructive" />
            </div>
            <div className="space-y-2">
              <h3 className="text-lg font-semibold">{errorTitle}</h3>
              <p className="text-sm text-muted-foreground">{displayMessage}</p>
            </div>
            {onRetry && (
              <Button
                type="button"
                variant="outline"
                onClick={onRetry}
                disabled={isRetrying}
                className="gap-2"
              >
                <RefreshCw
                  className={cn("h-4 w-4", isRetrying && "animate-spin")}
                />
                {retryLabel}
              </Button>
            )}
          </div>
        </div>
      </div>
    );
  }

  if (isEmpty) {
    return (
      <div className="rounded-lg border bg-card px-6 py-10 text-center text-sm text-muted-foreground">
        {emptyMessage}
      </div>
    );
  }

  return <>{children}</>;
}

interface ApiPollingPausedProps {
  title?: string;
  message: string;
  error?: Error | null;
  onRetry: () => void;
  isRetrying?: boolean;
  className?: string;
}

export function ApiPollingPaused({
  title = "Live polling paused",
  message,
  error = null,
  onRetry,
  isRetrying = false,
  className,
}: ApiPollingPausedProps) {
  const status = (error as { response?: { status?: number } } | null)?.response
    ?.status;
  const statusSuffix = status ? ` (HTTP ${status})` : "";

  return (
    <Card
      className={cn("w-full border-destructive/50 bg-destructive/5", className)}
      role="alert"
    >
      <CardContent className="flex flex-col gap-3 px-6 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex min-w-0 items-center gap-3">
          <div className="rounded-full bg-destructive/10 p-2 text-destructive">
            <AlertCircle className="h-4 w-4" />
          </div>
          <div className="min-w-0">
            <p className="font-medium text-destructive">
              {title}
              {statusSuffix}
            </p>
            <p className="text-sm text-muted-foreground">{message}</p>
          </div>
        </div>
        <Button
          variant="outline"
          size="sm"
          onClick={onRetry}
          disabled={isRetrying}
          className="shrink-0 gap-2"
        >
          <RefreshCw
            className={cn("h-3.5 w-3.5", isRetrying && "animate-spin")}
          />
          Resume Polling
        </Button>
      </CardContent>
    </Card>
  );
}
