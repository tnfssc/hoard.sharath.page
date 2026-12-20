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
import { formatBytes } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";

import { adminOrgsQuery, hoard } from "@/lib/hoard";
import { fromForm, toForm, type QuotaForm } from "@/lib/quota-form";

export const Route = createFileRoute("/orgs")({
  component: Orgs,
});

function Orgs() {
  const orgs = useQuery(adminOrgsQuery);

  return (
    <>
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Organizations</h1>
        <p className="text-sm text-muted-foreground">
          Storage usage and quotas per organization. Leave empty to follow the platform default.
        </p>
      </div>
      {orgs.isError ? (
        <p className="text-sm text-muted-foreground">Organizations could not be loaded. Refresh to retry.</p>
      ) : orgs.isPending ? (
        <Skeleton className="h-64 w-full" />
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

function QuotaDialog({ org, defaults }: { org: AdminOrg; defaults: QuotaLimits }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [form, setForm] = useState<QuotaForm>(() => toForm(org.overrides));
  const [errors, setErrors] = useState<Partial<QuotaForm>>({});

  const save = useMutation({
    mutationFn: (overrides: AdminOrg["overrides"]) => hoard.admin.setQuota(org.id, overrides),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["admin", "orgs"] });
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
          <DialogDescription>Leave empty to use the platform default.</DialogDescription>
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
            <Field data-invalid={errors.storageBytes ? true : undefined}>
              <FieldLabel htmlFor={`${org.id}-storageBytes`}>
                Storage <span className="font-normal text-muted-foreground">(MiB)</span>
              </FieldLabel>
              <Input
                id={`${org.id}-storageBytes`}
                inputMode="numeric"
                placeholder={`Default: ${formatBytes(defaults.storageBytes)}`}
                aria-invalid={errors.storageBytes ? true : undefined}
                value={form.storageBytes}
                onChange={(e) => setForm({ storageBytes: e.target.value })}
              />
              {errors.storageBytes ? (
                <FieldError>{errors.storageBytes}</FieldError>
              ) : (
                <FieldDescription>Default: {formatBytes(defaults.storageBytes)}</FieldDescription>
              )}
            </Field>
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
