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

/* eslint-disable react-hooks/incompatible-library */
import {
  type Dispatch,
  type ReactNode,
  type SetStateAction,
  useEffect,
  useState,
} from "react";
import {
  ColumnDef,
  ColumnFiltersState,
  SortingState,
  VisibilityState,
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from "@tanstack/react-table";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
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
  ChevronLeft,
  ChevronRight,
  ChevronsLeft,
  ChevronsRight,
  Search,
  Inbox,
  X,
  Columns3,
} from "lucide-react";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";

interface DataTableProps<TData, TValue> {
  columns: ColumnDef<TData, TValue>[];
  data: TData[];
  searchPlaceholder?: string;
  hideSearch?: boolean;
  hidePagination?: boolean;
  emptyState?: ReactNode;
  filterSlot?: ReactNode;
  searchValue?: string;
  onSearchChange?: (value: string) => void;
  onRowClick?: (row: TData) => void;
  getRowId?: (row: TData, index: number) => string;
  getRowClassName?: (row: TData) => string;
  getRowStyle?: (row: TData) => React.CSSProperties;
  defaultColumnVisibility?: VisibilityState;
  columnVisibility?: VisibilityState;
  onColumnVisibilityChange?: Dispatch<SetStateAction<VisibilityState>>;
  columnVisibilityStorageKey?: string;
  columnVisibilityOptions?: string[];
  columnLabels?: Record<string, string>;
  tableClassName?: string;
  paginationClassName?: string;
  searchClassName?: string;
  // Server-side pagination
  serverPage?: number;
  serverPageCount?: number;
  serverTotal?: number;
  serverPageSize?: number;
  onServerPageChange?: (page: number) => void;
  onServerPageSizeChange?: (size: number) => void;
}

export function DataTable<TData, TValue>({
  columns,
  data,
  searchPlaceholder = "Search...",
  hideSearch = false,
  hidePagination = false,
  emptyState,
  filterSlot,
  searchValue,
  onSearchChange,
  onRowClick,
  getRowId,
  getRowClassName,
  getRowStyle,
  defaultColumnVisibility,
  columnVisibility: controlledColumnVisibility,
  onColumnVisibilityChange: setControlledColumnVisibility,
  columnVisibilityStorageKey,
  columnVisibilityOptions,
  columnLabels,
  tableClassName,
  paginationClassName,
  searchClassName,
  serverPage,
  serverPageCount,
  serverTotal,
  serverPageSize,
  onServerPageChange,
  onServerPageSizeChange,
}: DataTableProps<TData, TValue>) {
  const isServerPaginated =
    serverPage !== undefined &&
    serverPageCount !== undefined &&
    onServerPageChange !== undefined;
  const [sorting, setSorting] = useState<SortingState>([]);
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([]);
  const [internalColumnVisibility, setInternalColumnVisibility] =
    useState<VisibilityState>(() => {
      if (typeof window === "undefined" || !columnVisibilityStorageKey)
        return defaultColumnVisibility ?? {};
      try {
        const stored = window.localStorage.getItem(columnVisibilityStorageKey);
        if (!stored) return defaultColumnVisibility ?? {};
        return {
          ...(defaultColumnVisibility ?? {}),
          ...(JSON.parse(stored) as VisibilityState),
        };
      } catch {
        return defaultColumnVisibility ?? {};
      }
    });
  const [internalFilter, setInternalFilter] = useState("");
  const isControlled =
    searchValue !== undefined && onSearchChange !== undefined;
  const globalFilter = isControlled ? searchValue : internalFilter;
  const columnVisibility =
    controlledColumnVisibility ?? internalColumnVisibility;
  const setColumnVisibility =
    setControlledColumnVisibility ?? setInternalColumnVisibility;

  const handleGlobalFilterChange = (
    updater: string | ((old: string) => string),
  ) => {
    const next =
      typeof updater === "function" ? updater(globalFilter) : updater;
    if (isControlled) {
      onSearchChange!(next);
    } else {
      setInternalFilter(next);
    }
  };

  useEffect(() => {
    if (!columnVisibilityStorageKey) return;
    window.localStorage.setItem(
      columnVisibilityStorageKey,
      JSON.stringify(columnVisibility),
    );
  }, [columnVisibility, columnVisibilityStorageKey]);

  const table = useReactTable({
    data,
    columns,
    getRowId,
    getCoreRowModel: getCoreRowModel(),
    ...(isServerPaginated
      ? {}
      : { getPaginationRowModel: getPaginationRowModel() }),
    manualPagination: isServerPaginated,
    pageCount: isServerPaginated ? serverPageCount : undefined,
    onSortingChange: setSorting,
    getSortedRowModel: getSortedRowModel(),
    onColumnFiltersChange: setColumnFilters,
    getFilteredRowModel: getFilteredRowModel(),
    onColumnVisibilityChange: setColumnVisibility,
    onGlobalFilterChange: handleGlobalFilterChange,
    globalFilterFn: "includesString",
    state: {
      sorting,
      columnFilters,
      columnVisibility,
      globalFilter,
    },
  });

  const defaultEmptyState = (
    <div className="flex flex-col items-center justify-center py-8 gap-3 text-muted-foreground">
      <Inbox className="h-8 w-8 opacity-40" />
      <div className="text-center">
        <p className="text-sm font-medium">No results found</p>
        {globalFilter && (
          <p className="text-xs mt-1">Try adjusting your search</p>
        )}
      </div>
    </div>
  );

  const columnOptions = columnVisibilityOptions
    ? table
        .getAllLeafColumns()
        .filter((column) => columnVisibilityOptions.includes(column.id))
    : [];
  const columnControls =
    columnOptions.length > 0 ? (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-8 gap-1.5 text-xs"
          >
            <Columns3 className="h-3.5 w-3.5" />
            Show
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-44">
          <DropdownMenuLabel className="text-xs text-muted-foreground">
            Show columns
          </DropdownMenuLabel>
          {columnOptions.map((column) => (
            <DropdownMenuCheckboxItem
              key={column.id}
              checked={column.getIsVisible()}
              onCheckedChange={(checked) =>
                column.toggleVisibility(Boolean(checked))
              }
            >
              {columnLabels?.[column.id] ?? column.id}
            </DropdownMenuCheckboxItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
    ) : null;

  return (
    <div className="space-y-4">
      {!hideSearch && (
        <div className="flex items-center gap-2">
          <div className={cn("relative flex-1", searchClassName)}>
            <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              placeholder={searchPlaceholder}
              value={globalFilter ?? ""}
              onChange={(event) =>
                handleGlobalFilterChange(String(event.target.value))
              }
              className="pl-9 pr-8"
            />
            {globalFilter && (
              <button
                type="button"
                onClick={() => handleGlobalFilterChange("")}
                className="absolute right-2.5 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground transition-colors cursor-pointer"
                aria-label="Clear search"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
          {filterSlot}
          {columnControls}
        </div>
      )}
      {hideSearch && columnControls && (
        <div className="flex justify-end">{columnControls}</div>
      )}
      <div className="rounded-md border">
        <Table className={tableClassName}>
          <TableHeader>
            {table.getHeaderGroups().map((headerGroup) => (
              <TableRow key={headerGroup.id}>
                {headerGroup.headers.map((header) => {
                  return (
                    <TableHead key={header.id}>
                      {header.isPlaceholder
                        ? null
                        : flexRender(
                            header.column.columnDef.header,
                            header.getContext(),
                          )}
                    </TableHead>
                  );
                })}
              </TableRow>
            ))}
          </TableHeader>
          <TableBody>
            {table.getRowModel().rows?.length ? (
              table.getRowModel().rows.map((row) => {
                const reactRowId =
                  getRowId?.(row.original, row.index) ?? row.id;

                return (
                  <TableRow
                    key={reactRowId}
                    data-state={row.getIsSelected() && "selected"}
                    className={cn(
                      "transition-colors hover:bg-muted/50",
                      onRowClick && "cursor-pointer",
                      getRowClassName?.(row.original),
                    )}
                    style={getRowStyle?.(row.original)}
                    onClick={() => onRowClick?.(row.original)}
                  >
                    {row.getVisibleCells().map((cell) => (
                      <TableCell key={`${reactRowId}-${cell.column.id}`}>
                        {flexRender(
                          cell.column.columnDef.cell,
                          cell.getContext(),
                        )}
                      </TableCell>
                    ))}
                  </TableRow>
                );
              })
            ) : (
              <TableRow>
                <TableCell
                  colSpan={columns.length}
                  className="h-24 text-center"
                >
                  {emptyState || defaultEmptyState}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </div>
      {!hidePagination && (
        <div
          className={cn(
            "flex items-center justify-between px-2",
            paginationClassName,
          )}
        >
          {isServerPaginated ? (
            <>
              <div className="flex items-center gap-4">
                {onServerPageSizeChange && serverPageSize !== undefined && (
                  <div className="flex items-center gap-2">
                    <p className="text-sm text-muted-foreground">
                      Rows per page
                    </p>
                    <Select
                      value={`${serverPageSize}`}
                      onValueChange={(value) => {
                        onServerPageSizeChange(Number(value));
                      }}
                    >
                      <SelectTrigger
                        aria-label="Rows per page"
                        className="h-8 w-[70px]"
                      >
                        <SelectValue placeholder={serverPageSize} />
                      </SelectTrigger>
                      <SelectContent side="top">
                        {[10, 20, 30, 40, 50].map((size) => (
                          <SelectItem key={size} value={`${size}`}>
                            {size}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                )}
                <p className="text-sm text-muted-foreground">
                  {serverTotal !== undefined
                    ? `${serverTotal} row${serverTotal !== 1 ? "s" : ""}`
                    : `${serverPage} of ${serverPageCount} pages`}
                </p>
              </div>
              <div className="flex items-center space-x-2">
                <div className="text-sm font-medium">
                  {serverPage} of {serverPageCount}
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => onServerPageChange(1)}
                  disabled={serverPage <= 1}
                  aria-label="First page"
                >
                  <ChevronsLeft className="h-4 w-4" />
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => onServerPageChange(serverPage - 1)}
                  disabled={serverPage <= 1}
                  aria-label="Previous page"
                >
                  <ChevronLeft className="h-4 w-4" />
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => onServerPageChange(serverPage + 1)}
                  disabled={serverPage >= serverPageCount}
                  aria-label="Next page"
                >
                  <ChevronRight className="h-4 w-4" />
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => onServerPageChange(serverPageCount)}
                  disabled={serverPage >= serverPageCount}
                  aria-label="Last page"
                >
                  <ChevronsRight className="h-4 w-4" />
                </Button>
              </div>
            </>
          ) : (
            <>
              <div className="flex items-center gap-4">
                <div className="flex items-center gap-2">
                  <p className="text-sm text-muted-foreground">Rows per page</p>
                  <Select
                    value={`${table.getState().pagination.pageSize}`}
                    onValueChange={(value) => {
                      table.setPageSize(Number(value));
                    }}
                  >
                    <SelectTrigger className="h-8 w-[70px]">
                      <SelectValue
                        placeholder={table.getState().pagination.pageSize}
                      />
                    </SelectTrigger>
                    <SelectContent side="top">
                      {[10, 20, 30, 40, 50].map((pageSize) => (
                        <SelectItem key={pageSize} value={`${pageSize}`}>
                          {pageSize}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="text-sm text-muted-foreground">
                  {table.getFilteredRowModel().rows.length} of{" "}
                  {table.getCoreRowModel().rows.length} row
                  {table.getCoreRowModel().rows.length !== 1 ? "s" : ""}
                </div>
              </div>
              {table.getPageCount() > 1 && (
                <div className="flex items-center space-x-2">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => table.setPageIndex(0)}
                    disabled={!table.getCanPreviousPage()}
                    aria-label="First page"
                  >
                    <ChevronsLeft className="h-4 w-4" />
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => table.previousPage()}
                    disabled={!table.getCanPreviousPage()}
                    aria-label="Previous page"
                  >
                    <ChevronLeft className="h-4 w-4" />
                  </Button>
                  <div className="text-sm font-medium">
                    {table.getState().pagination.pageIndex + 1} of{" "}
                    {table.getPageCount()}
                  </div>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => table.nextPage()}
                    disabled={!table.getCanNextPage()}
                    aria-label="Next page"
                  >
                    <ChevronRight className="h-4 w-4" />
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => table.setPageIndex(table.getPageCount() - 1)}
                    disabled={!table.getCanNextPage()}
                    aria-label="Last page"
                  >
                    <ChevronsRight className="h-4 w-4" />
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
