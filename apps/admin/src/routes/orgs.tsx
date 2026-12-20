import type { AdminOrgRow, OrgQuotaRow, QuotaLimits, QuotaOverrides } from "@hoard/sdk";
import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@hoard/ui/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { formatBytes, formatNumber } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";

import { configQuery } from "@/lib/hoard";
import { useLive } from "@/lib/live";
import { QUOTA_FIELDS, effectiveLimits, fromForm, toForm, type QuotaForm } from "@/lib/quota-form";

export const Route = createFileRoute("/orgs")({
  component: Orgs,
});

function Orgs() {
  const live = useLive();
  const appsEnabled = useQuery(configQuery).data?.appsEnabled ?? false;
  // Live join: orgs (members, usage) with their quota rows.
  const orgs = useLiveQuery((q) =>
    q
      .from({ o: live.orgs })
      .leftJoin({ q: live.quotas }, ({ o, q }) => eq(o.id, q.orgId))
      .orderBy(({ o }) => o.createdAt, "asc"),
  );

  return (
    <>
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Organizations</h1>
        <p className="text-sm text-muted-foreground">
          Usage and quotas per organization. Empty quota fields follow the platform defaults.
        </p>
      </div>
      {orgs.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Organizations could not be loaded. Refresh to retry.</p>
      ) : !orgs.isReady ? (
        <Skeleton className="h-64 w-full" />
      ) : orgs.data.length === 0 ? (
        <p className="text-sm text-muted-foreground">No organizations yet.</p>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Organization</TableHead>
                <TableHead className="text-right">Members</TableHead>
                <TableHead>Storage</TableHead>
                {appsEnabled ? <TableHead>Apps</TableHead> : null}
                {appsEnabled ? <TableHead>Functions</TableHead> : null}
                <TableHead className="w-24">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {orgs.data.map(({ o, q }) => (
                // Target of the apps page's org links (#<orgId>).
                <TableRow key={o.id} id={o.id} className="scroll-mt-20 target:bg-muted">
                  <TableCell>
                    <div className="font-medium">{o.name}</div>
                    <div className="font-mono text-xs text-muted-foreground">{o.slug}</div>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{o.members}</TableCell>
                  <TableCell className="tabular-nums">
                    {formatBytes(o.usage.storageBytes)} / {q ? formatBytes(q.limits.storageBytes) : "…"}
                  </TableCell>
                  {appsEnabled ? (
                    <TableCell className="tabular-nums">
                      {o.usage.apps} / {q?.limits.maxApps ?? "…"}
                    </TableCell>
                  ) : null}
                  {appsEnabled ? (
                    <TableCell className="tabular-nums text-muted-foreground">
                      {q ? `${formatNumber(q.limits.fnRequestsPerDay)}/day · ${q.limits.cpuMsPerRequest} ms` : "…"}
                    </TableCell>
                  ) : null}
                  <TableCell className="text-right">
                    {q ? <QuotaDialog org={o} quota={q} appsEnabled={appsEnabled} /> : null}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

function describeDefault(key: keyof QuotaLimits, d: QuotaLimits): string {
  const v = d[key];
  if (key === "storageBytes") return formatBytes(v);
  if (key === "cpuMsPerRequest") return `${v} ms`;
  return formatNumber(v);
}

function QuotaDialog({ org, quota, appsEnabled }: { org: AdminOrgRow; quota: OrgQuotaRow; appsEnabled: boolean }) {
  const { quotas } = useLive();
  const visibleFields = appsEnabled ? QUOTA_FIELDS : QUOTA_FIELDS.filter((f) => f.key === "storageBytes");
  const defaults = quota.defaults ?? quota.limits;
  const [open, setOpen] = useState(false);
  const [form, setForm] = useState<QuotaForm>(() => toForm(quota.overrides));
  const [errors, setErrors] = useState<Partial<QuotaForm>>({});
  const [saveError, setSaveError] = useState<unknown>(null);
  const [saving, setSaving] = useState(false);

  // Optimistic: the table shows the new limits at once; the dialog stays
  // open until the server confirms, so a refusal shows here and rolls back.
  function save(overrides: QuotaOverrides) {
    setSaving(true);
    setSaveError(null);
    const tx = quotas.update(org.id, (d) => {
      d.overrides = overrides;
      d.limits = effectiveLimits(overrides, defaults);
    });
    tx.when("settled")
      .then(() => setOpen(false))
      .catch((err: unknown) => setSaveError(err ?? new Error("Not saved")))
      .finally(() => setSaving(false));
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) {
          setForm(toForm(quota.overrides));
          setErrors({});
          setSaveError(null);
        }
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          Quota
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Quota for {org.name}</DialogTitle>
          <DialogDescription>Leave a field empty to use the platform default.</DialogDescription>
        </DialogHeader>
        <form
          id={`quota-${org.id}`}
          onSubmit={(e) => {
            e.preventDefault();
            const parsed = fromForm(form);
            if ("errors" in parsed) {
              setErrors(parsed.errors);
              return;
            }
            setErrors({});
            save(parsed.overrides);
          }}
        >
          <FieldGroup className="gap-5">
            {saveError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(saveError)}</AlertDescription>
              </Alert>
            ) : null}
            {visibleFields.map((f) => {
              const id = `${org.id}-${f.key}`;
              const err = errors[f.key];
              return (
                <Field key={f.key} data-invalid={err ? true : undefined}>
                  <FieldLabel htmlFor={id}>
                    {f.label} <span className="font-normal text-muted-foreground">({f.unit})</span>
                  </FieldLabel>
                  <Input
                    id={id}
                    inputMode="numeric"
                    placeholder={`Default: ${describeDefault(f.key, defaults)}`}
                    aria-invalid={err ? true : undefined}
                    value={form[f.key]}
                    onChange={(e) => setForm({ ...form, [f.key]: e.target.value })}
                  />
                  {err ? (
                    <FieldError>{err}</FieldError>
                  ) : (
                    <FieldDescription>Default: {describeDefault(f.key, defaults)}</FieldDescription>
                  )}
                </Field>
              );
            })}
          </FieldGroup>
        </form>
        <DialogFooter>
          <Button type="submit" form={`quota-${org.id}`} disabled={saving}>
            {saving ? "Saving…" : "Save quota"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
