import type { ApiKey } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import { Alert, AlertDescription, AlertTitle } from "@hoard/ui/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@hoard/ui/components/ui/alert-dialog";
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
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Field, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { relativeTime } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { KeyRound, Plus } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { apiKeysQuery, hoard, meQuery } from "@/lib/hoard";

export const Route = createFileRoute("/app/api-keys")({
  component: ApiKeys,
});

function ApiKeys() {
  const keys = useQuery(apiKeysQuery);
  const me = useQuery(meQuery).data;
  const isAdmin = me?.activeOrg?.role === "admin";
  const canRevoke = (k: ApiKey) => isAdmin || k.userId === me?.user?.id;

  return (
    <>
      <PageHeader
        title="API keys"
        description="Keys let CLIs and coding agents upload and manage files in this organization."
        actions={<CreateKeyDialog />}
      />
      {keys.isError ? (
        <p className="text-sm text-muted-foreground">API keys could not be loaded. Refresh to retry.</p>
      ) : keys.isPending ? (
        <Skeleton className="h-40 w-full" />
      ) : keys.data.apiKeys.length === 0 ? (
        <Empty className="min-h-64 border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <KeyRound />
            </EmptyMedia>
            <EmptyTitle>No API keys</EmptyTitle>
            <EmptyDescription>Create a key to upload from the CLI or give an agent access.</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Key</TableHead>
                <TableHead>Created</TableHead>
                <TableHead>Last used</TableHead>
                <TableHead className="w-24">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {keys.data.apiKeys.map((k) => (
                <TableRow key={k.id}>
                  <TableCell className="font-medium">{k.name}</TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">{k.prefix}…</TableCell>
                  <TableCell className="text-muted-foreground">{relativeTime(k.createdAt)}</TableCell>
                  <TableCell className="text-muted-foreground">
                    {k.lastUsedAt ? relativeTime(k.lastUsedAt) : "Never"}
                  </TableCell>
                  <TableCell className="text-right">{canRevoke(k) ? <RevokeKey apiKey={k} /> : null}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

function CreateKeyDialog() {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [secret, setSecret] = useState<string | null>(null);
  const create = useMutation({
    mutationFn: () => hoard.org.createApiKey(name),
    onSuccess: (res) => {
      setSecret(res.key);
      void queryClient.invalidateQueries({ queryKey: ["org", "api-keys"] });
    },
  });

  function reset(next: boolean) {
    setOpen(next);
    if (!next) {
      setName("");
      setSecret(null);
      create.reset();
    }
  }

  return (
    <Dialog open={open} onOpenChange={reset}>
      <DialogTrigger asChild>
        <Button>
          <Plus />
          Create key
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{secret ? "Copy your new key" : "Create an API key"}</DialogTitle>
          <DialogDescription>
            {secret
              ? "Send it as Authorization: Bearer <key>."
              : 'Name it after where it will live, like "laptop CLI".'}
          </DialogDescription>
        </DialogHeader>
        {secret ? (
          <div className="space-y-3">
            <Alert>
              <AlertTitle>Shown once</AlertTitle>
              <AlertDescription>
                Hoard stores only a hash. If you lose this key, revoke it and create another.
              </AlertDescription>
            </Alert>
            <div className="flex items-center gap-2">
              <Input
                readOnly
                value={secret}
                className="font-mono text-xs"
                aria-label="API key"
                onFocus={(e) => e.currentTarget.select()}
              />
              <CopyButton text={secret} />
            </div>
          </div>
        ) : (
          <form
            id="create-key"
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate();
            }}
          >
            <FieldGroup>
              {create.isError ? (
                <Alert variant="destructive">
                  <AlertDescription>{humanError(create.error)}</AlertDescription>
                </Alert>
              ) : null}
              <Field>
                <FieldLabel htmlFor="key-name">Name</FieldLabel>
                <Input id="key-name" required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
              </Field>
            </FieldGroup>
          </form>
        )}
        <DialogFooter>
          {secret ? (
            <Button onClick={() => reset(false)}>Done</Button>
          ) : (
            <Button type="submit" form="create-key" disabled={create.isPending}>
              {create.isPending ? "Creating…" : "Create key"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function RevokeKey({ apiKey }: { apiKey: ApiKey }) {
  const queryClient = useQueryClient();
  const revoke = useMutation({
    mutationFn: () => hoard.org.revokeApiKey(apiKey.id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["org", "api-keys"] }),
    onError: (err) => toast.error(humanError(err)),
  });

  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>
        <Button variant="ghost" size="sm" disabled={revoke.isPending}>
          Revoke
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Revoke "{apiKey.name}"?</AlertDialogTitle>
          <AlertDialogDescription>
            Anything using this key stops working immediately. This can't be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction onClick={() => revoke.mutate()}>Revoke key</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
