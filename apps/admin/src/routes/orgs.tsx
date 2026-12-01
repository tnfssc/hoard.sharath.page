import type { AdminOrg, QuotaLimits } from "@hoard/sdk";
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
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";

import { orgsQuery, hoard } from "@/lib/hoard";
import { QUOTA_FIELDS, fromForm, toForm, type QuotaForm } from "@/lib/quota-form";

export const Route = createFileRoute("/orgs")({
  component: Orgs,
});

function Orgs() {
  const orgs = useQuery(orgsQuery);

  return (
    <>
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Organizations</h1>
        <p className="text-sm text-muted-foreground">
          Usage and quotas per organization. Empty quota fields follow the platform defaults.
        </p>
      </div>
      {orgs.isPending ? (
        <Skeleton className="h-64 w-full" />
      ) : orgs.isError ? (
        <p className="text-sm text-muted-foreground">{humanError(orgs.error, "Organizations could not be loaded.")}</p>
      ) : orgs.data.orgs.length === 0 ? (
        <p className="text-sm text-muted-foreground">No organizations yet.</p>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Organization</TableHead>
                <TableHead className="text-right">Members</TableHead>
                <TableHead>Storage</TableHead>
                <TableHead>Apps</TableHead>
                <TableHead>Functions</TableHead>
                <TableHead className="w-24">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {orgs.data.orgs.map((o) => (
                <TableRow key={o.id}>
                  <TableCell>
                    <div className="font-medium">{o.name}</div>
                    <div className="font-mono text-xs text-muted-foreground">{o.slug}</div>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{o.members}</TableCell>
                  <TableCell className="tabular-nums">
                    {formatBytes(o.usage.storageBytes)} / {formatBytes(o.limits.storageBytes)}
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {o.usage.apps} / {o.limits.maxApps}
                  </TableCell>
                  <TableCell className="tabular-nums text-muted-foreground">
                    {formatNumber(o.limits.fnRequestsPerDay)}/day · {o.limits.cpuMsPerRequest} ms
                  </TableCell>
                  <TableCell className="text-right">
                    <QuotaDialog org={o} defaults={orgs.data.defaults} />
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

function QuotaDialog({ org, defaults }: { org: AdminOrg; defaults: QuotaLimits }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [form, setForm] = useState<QuotaForm>(() => toForm(org.overrides));
  const [errors, setErrors] = useState<Partial<QuotaForm>>({});

  const save = useMutation({
    mutationFn: (o: Parameters<typeof hoard.admin.setQuota>[1]) => hoard.admin.setQuota(org.id, o),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["admin"] });
      setOpen(false);
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) {
          setForm(toForm(org.overrides));
          setErrors({});
          save.reset();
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
            save.mutate(parsed.overrides);
          }}
        >
          <FieldGroup className="gap-5">
            {save.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(save.error)}</AlertDescription>
              </Alert>
            ) : null}
            {QUOTA_FIELDS.map((f) => {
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
          <Button type="submit" form={`quota-${org.id}`} disabled={save.isPending}>
            {save.isPending ? "Saving…" : "Save quota"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
