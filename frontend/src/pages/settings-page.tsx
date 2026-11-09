/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useRef, useState, type FormEvent } from "react";
import {
  AlertCircle,
  CircleOff,
  Cloud,
  Database,
  History,
  Info,
  Loader2,
  Pencil,
  RotateCcw,
} from "lucide-react";
import { toast } from "sonner";
import { ApiStateHandler } from "@/components/api-state-handler";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { CardTableHeader } from "@/components/ui/card-table-header";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { useSettings, useUpdateSettings } from "@/queries/settings";
import {
  persistenceMode,
  persistenceModes,
  type PersistenceMode,
} from "@/types/api/settings";

function CfnNotice({ internal }: { internal: boolean }) {
  return (
    <div className="flex gap-2 rounded-md border border-amber-400/25 bg-amber-400/5 p-3 text-sm text-amber-200">
      <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <p>
        Delivery is best effort.{" "}
        {internal
          ? "Both destinations must confirm storage; unsent records may be lost during outages or restarts."
          : "CFN confirms delivery after saving each record; unsent records may be lost during outages or restarts."}
      </p>
    </div>
  );
}

function StorageDestinations({
  mode,
  stacked = false,
}: {
  mode: PersistenceMode;
  stacked?: boolean;
}) {
  const selected = persistenceMode(mode);
  const destinations = [
    {
      label: "Internal storage",
      icon: Database,
      status: selected.usesInternal ? "Enabled" : "Disabled",
      description: selected.usesInternal
        ? "New records are saved to PostgreSQL."
        : "No new records are written internally.",
      tone: selected.usesInternal
        ? "border-emerald-400/20 bg-emerald-400/10 text-emerald-200"
        : "border-border text-muted-foreground",
    },
    {
      label: "CFN delivery",
      icon: Cloud,
      status: selected.usesCfn ? "Selected" : "Not selected",
      description: selected.usesCfn
        ? "New records are delivered to CFN and acknowledged after storage."
        : "CFN is not a destination for new records.",
      tone: selected.usesCfn
        ? "border-amber-400/25 bg-amber-400/10 text-amber-200"
        : "border-border text-muted-foreground",
    },
  ];
  return (
    <dl
      className={`grid gap-3 ${stacked ? "" : "sm:grid-cols-2"}`}
      aria-label="Storage destinations"
    >
      {destinations.map(({ label, icon: Icon, status, description, tone }) => (
        <div key={label} className="min-w-0 rounded-lg border bg-muted/10 p-4">
          <dt className="flex items-center gap-2 text-sm font-medium">
            <Icon className="size-4 text-muted-foreground" aria-hidden="true" />
            {label}
          </dt>
          <dd className="mt-3 space-y-2">
            <Badge variant="outline" className={tone}>
              {status}
            </Badge>
            <p className="text-xs leading-5 text-muted-foreground">
              {description}
            </p>
          </dd>
        </div>
      ))}
    </dl>
  );
}

export function SettingsPage() {
  const settings = useSettings();
  const [editing, setEditing] = useState(false);
  const editButton = useRef<HTMLButtonElement>(null);
  const active = settings.data ? persistenceMode(settings.data) : undefined;
  const ModeIcon = active?.usesInternal
    ? Database
    : active?.usesCfn
      ? Cloud
      : CircleOff;

  async function refresh() {
    const result = await settings.refetch();
    if (result.isError) toast.error("Could not refresh settings");
    else toast.success("Settings refreshed");
  }

  return (
    <div className="space-y-6 capitalize">
      <div>
        <h1 className="text-2xl font-bold">Settings</h1>
        <p className="text-muted-foreground">
          Manage the proxy's runtime configuration.
        </p>
      </div>
      <Tabs defaultValue="audit-store" className="gap-6">
        <TabsList variant="underline" aria-label="Settings sections">
          <TabsTrigger value="audit-store" className="capitalize">
            Audit store
          </TabsTrigger>
        </TabsList>
        <TabsContent value="audit-store">
          <ApiStateHandler
            isLoading={settings.isPending}
            isError={settings.isError}
            error={settings.error}
            errorTitle="Settings unavailable"
            loadingRows={3}
            onRetry={() => void refresh()}
            isRetrying={settings.isFetching}
          >
            {active && (
              <Card data-testid="audit-persistence-setting">
                <CardTableHeader
                  title="Audit persistence"
                  description="Choose where new audit records are stored."
                  refresh={{
                    onRefresh: () => void refresh(),
                    isLoading: settings.isFetching,
                    tooltip: "Refresh settings",
                  }}
                />
                <CardContent className="space-y-4 pt-5">
                  <div className="flex flex-wrap items-start justify-between gap-4 border-t pt-5">
                    <div className="flex min-w-0 items-start gap-3">
                      <div className="rounded-lg border border-cyan-400/20 bg-cyan-400/5 p-2.5 text-cyan-300">
                        <ModeIcon className="size-5" aria-hidden="true" />
                      </div>
                      <div className="min-w-0 space-y-1">
                        <p className="text-xs text-muted-foreground">
                          Active mode
                        </p>
                        <h2 className="text-lg font-semibold">
                          {active.label}
                        </h2>
                        <p className="text-sm text-muted-foreground">
                          {active.description}
                        </p>
                      </div>
                    </div>
                    <Button
                      ref={editButton}
                      variant="outline"
                      onClick={() => setEditing(true)}
                      aria-label="Edit audit persistence"
                      className="gap-2 capitalize"
                    >
                      <Pencil className="size-4" />
                      Edit
                    </Button>
                  </div>
                  <StorageDestinations mode={active.value} />
                  {active.usesCfn && (
                    <CfnNotice internal={active.usesInternal} />
                  )}
                  <div className="flex flex-wrap gap-x-6 gap-y-2 border-t pt-4 text-xs text-muted-foreground">
                    <p className="flex items-center gap-2">
                      <History className="size-3.5" aria-hidden="true" />
                      Existing records are kept
                    </p>
                    <p className="flex items-center gap-2">
                      <RotateCcw className="size-3.5" aria-hidden="true" />
                      Resets on backend restart
                    </p>
                  </div>
                </CardContent>
              </Card>
            )}
          </ApiStateHandler>
        </TabsContent>
      </Tabs>
      {editing && active && (
        <PersistenceSheet
          initialMode={active.value}
          onClose={() => setEditing(false)}
          onCloseAutoFocus={() => editButton.current?.focus()}
        />
      )}
    </div>
  );
}

function PersistenceSheet({
  initialMode,
  onClose,
  onCloseAutoFocus,
}: {
  initialMode: PersistenceMode;
  onClose: () => void;
  onCloseAutoFocus: () => void;
}) {
  const [mode, setMode] = useState(initialMode);
  const update = useUpdateSettings();
  const selected = persistenceMode(mode);

  async function apply() {
    if (update.isPending || mode === initialMode) return;
    const toastId = toast.loading("Updating audit persistence");
    try {
      const saved = await update.mutateAsync(mode);
      toast.success("Audit persistence updated", {
        id: toastId,
        description: persistenceMode(saved).label,
      });
      onClose();
    } catch (error) {
      toast.error("Could not update audit persistence", {
        id: toastId,
        description: error instanceof Error ? error.message : undefined,
      });
    }
  }

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void apply();
  }

  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open && !update.isPending) onClose();
      }}
    >
      <SheetContent
        side="right"
        className="w-[min(440px,95vw)] capitalize sm:max-w-[440px]"
        showCloseButton={!update.isPending}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          onCloseAutoFocus();
        }}
        onEscapeKeyDown={(event) => {
          if (update.isPending) event.preventDefault();
        }}
        onInteractOutside={(event) => {
          if (update.isPending) event.preventDefault();
        }}
      >
        <SheetHeader className="border-b px-5 py-4 pr-12">
          <SheetTitle>Edit audit persistence</SheetTitle>
          <SheetDescription>
            Change where new audit records are stored.
          </SheetDescription>
        </SheetHeader>
        <form
          onSubmit={save}
          className="flex min-h-0 flex-1 flex-col"
          aria-busy={update.isPending}
        >
          <div className="flex-1 space-y-5 overflow-y-auto px-5 py-4">
            <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
              <span className="text-muted-foreground">Current mode</span>
              <Badge variant="secondary">
                {persistenceMode(initialMode).label}
              </Badge>
            </div>
            <div className="space-y-2">
              <label htmlFor="persistence-mode" className="text-sm font-medium">
                Persistence mode
              </label>
              <Select
                value={mode}
                disabled={update.isPending}
                onValueChange={(value) => {
                  setMode(persistenceMode(value).value);
                  update.reset();
                }}
              >
                <SelectTrigger
                  id="persistence-mode"
                  className="w-full capitalize"
                  aria-describedby="persistence-description"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="capitalize">
                  {persistenceModes.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <p
                id="persistence-description"
                className="text-sm text-muted-foreground"
              >
                Choose the destinations for new records.
              </p>
            </div>
            <div
              role={
                update.isError
                  ? "alert"
                  : update.isPending
                    ? "status"
                    : undefined
              }
              aria-label={
                update.isPending ? "Updating audit persistence" : undefined
              }
              className="[&_button]:capitalize"
            >
              <ApiStateHandler
                isLoading={update.isPending}
                loadingRows={3}
                isError={update.isError}
                error={update.error}
                errorTitle="Could not update audit persistence"
                onRetry={() => void apply()}
                retryLabel="Retry save"
                isRetrying={update.isPending}
              >
                <section className="space-y-3" aria-label="Storage preview">
                  <div className="space-y-1">
                    <h3 className="text-sm font-medium">
                      {mode === initialMode
                        ? "Current behavior"
                        : "After saving"}
                    </h3>
                    <p className="text-sm text-muted-foreground">
                      {selected.description}
                    </p>
                  </div>
                  <StorageDestinations mode={mode} stacked />
                  {selected.usesCfn && (
                    <CfnNotice internal={selected.usesInternal} />
                  )}
                </section>
              </ApiStateHandler>
            </div>
            <div className="flex gap-2 rounded-lg bg-muted/20 p-3 text-xs leading-5 text-muted-foreground">
              <Info className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <div className="space-y-1">
                <p className="font-medium text-foreground">Runtime change</p>
                <p>
                  Applies immediately to this backend process. A restart
                  restores the mode configured by AUDIT_PERSISTENCE_MODE.
                </p>
                <p>
                  Existing records are kept. Skipped records are not recovered.
                </p>
              </div>
            </div>
          </div>
          <div className="flex justify-end gap-2 border-t px-5 py-4">
            <Button
              type="button"
              variant="outline"
              className="capitalize"
              disabled={update.isPending}
              onClick={onClose}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              disabled={update.isPending || mode === initialMode}
              className="gap-2 capitalize"
            >
              {update.isPending && <Loader2 className="size-4 animate-spin" />}
              {update.isPending ? "Saving…" : "Save changes"}
            </Button>
          </div>
        </form>
      </SheetContent>
    </Sheet>
  );
}
