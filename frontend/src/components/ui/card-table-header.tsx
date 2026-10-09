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

import { type ReactNode } from "react";
import { CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { RefreshCw, Search } from "lucide-react";

export interface CardTableHeaderFilterOption {
  value: string;
  label: string;
}

export interface CardTableHeaderFilter {
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  width?: string;
  options: CardTableHeaderFilterOption[];
}

export interface CardTableHeaderTextFilter {
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  width?: string;
}

export interface CardTableHeaderProps {
  title: string;
  description: ReactNode;
  refresh?: {
    onRefresh: () => void;
    isLoading?: boolean;
    tooltip?: string;
  };
  search?: {
    value: string;
    onChange: (value: string) => void;
    placeholder?: string;
  };
  filters?: CardTableHeaderFilter[];
  textFilters?: CardTableHeaderTextFilter[];
  actions?: ReactNode;
}

export function CardTableHeader({
  title,
  description,
  refresh,
  search,
  filters,
  textFilters,
  actions,
}: CardTableHeaderProps) {
  const hasSecondRow =
    search ||
    (filters && filters.length > 0) ||
    (textFilters && textFilters.length > 0) ||
    actions;

  return (
    <CardHeader className="px-6">
      <div className="flex items-center justify-between">
        <div className="space-y-2">
          <CardTitle>{title}</CardTitle>
          <CardDescription>{description}</CardDescription>
        </div>
        {refresh && (
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                onClick={refresh.onRefresh}
                disabled={refresh.isLoading}
                className="cursor-pointer"
                aria-label={refresh.tooltip ?? "Refresh"}
              >
                <RefreshCw
                  className={`h-4 w-4 ${refresh.isLoading ? "animate-spin" : ""}`}
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent>
              <p>{refresh.tooltip ?? "Refresh"}</p>
            </TooltipContent>
          </Tooltip>
        )}
      </div>
      {hasSecondRow && (
        <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
          {search ? (
            <div className="relative min-w-48 flex-1 sm:max-w-[50%]">
              <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                aria-label={search.placeholder ?? "Search..."}
                placeholder={search.placeholder ?? "Search..."}
                value={search.value}
                onChange={(e) => search.onChange(e.target.value)}
                className="pl-9"
              />
            </div>
          ) : (
            <div />
          )}
          <div className="flex items-center gap-2">
            {textFilters?.map((tf, i) => (
              <Input
                key={tf.placeholder ?? i}
                value={tf.value}
                onChange={(e) => tf.onChange(e.target.value)}
                placeholder={tf.placeholder ?? "Filter..."}
                className={tf.width ?? "w-36"}
              />
            ))}
            {filters?.map((filter, i) => (
              <Select
                key={filter.options[0]?.label ?? i}
                value={filter.value}
                onValueChange={filter.onChange}
              >
                <SelectTrigger
                  className={filter.width ?? "w-auto min-w-[140px]"}
                >
                  <SelectValue placeholder={filter.placeholder} />
                </SelectTrigger>
                <SelectContent>
                  {filter.options.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ))}
            {actions}
          </div>
        </div>
      )}
    </CardHeader>
  );
}
