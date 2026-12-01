import type { OAuthClient } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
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
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@hoard/ui/components/ui/select";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { relativeTime } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { useLiveQuery } from "@tanstack/react-db";
import { useMutation, useQuery } from "@tanstack/react-query";
import { KeySquare, Plus } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { DocsLink } from "@/components/docs-link";
import { Section } from "@/components/section";
import { PROVIDERS, baseUrlProblem, nameProblem, providerLabel, splitScopes, type ProviderId } from "@/lib/connectors";
import { hoard, presetsQuery } from "@/lib/hoard";
import { toastOnFailure, useLive } from "@/lib/live";

/**
 * OAuth apps the org registered with providers. Members see them (they pick
 * one to connect their own account); admins register, edit and delete them.
 * The client secret is write-only.
 */
export function OAuthClientsSection({ isAdmin }: { isAdmin: boolean }) {
  const { oauthClients } = useLive();
  const list = useLiveQuery((q) => q.from({ c: oauthClients }).orderBy(({ c }) => c.name, "asc"));

  return (
    <Section
      title="OAuth apps"
      description="Let members connect their own GitHub, Slack, Linear or Google accounts. The provider's client secret stays on the server."
      actions={isAdmin ? <OAuthClientDialog /> : null}
    >
      {list.isLoadingError ? (
        <p className="text-sm text-muted-foreground">OAuth apps could not be loaded. Refresh to retry.</p>
      ) : !list.isReady ? (
        <Skeleton className="h-32 w-full" />
      ) : list.data.length === 0 ? (
        <Empty className="min-h-48 border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <KeySquare />
            </EmptyMedia>
            <EmptyTitle>No OAuth apps</EmptyTitle>
            <EmptyDescription>
              {isAdmin
                ? "Register an OAuth app with a provider, then members can connect their accounts with one click."
                : "An org admin registers one before members can sign in with GitHub, Slack, Linear or Google."}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Provider</TableHead>
                <TableHead>Client ID</TableHead>
                <TableHead>Default scopes</TableHead>
                <TableHead>Updated</TableHead>
                {isAdmin ? (
                  <TableHead className="w-36">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                ) : null}
              </TableRow>
            </TableHeader>
            <TableBody>
              {list.data.map((c) => (
                <TableRow key={c.id}>
                  <TableCell className="font-mono text-sm font-medium">{c.name}</TableCell>
                  <TableCell>{providerLabel(c.preset)}</TableCell>
                  <TableCell className="max-w-48 truncate font-mono text-xs text-muted-foreground">
                    {c.clientId}
                  </TableCell>
                  <TableCell className="max-w-48 truncate font-mono text-xs text-muted-foreground">
                    {c.scopes.join(" ") || "None"}
                  </TableCell>
                  <TableCell className="text-muted-foreground">{relativeTime(c.updatedAt)}</TableCell>
                  {isAdmin ? (
                    <TableCell className="text-right">
                      <OAuthClientDialog client={c} />
                      <DeleteClient client={c} />
                    </TableCell>
                  ) : null}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </Section>
  );
}

function DeleteClient({ client }: { client: OAuthClient }) {
  const { oauthClients } = useLive();
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>
        <Button variant="ghost" size="sm">
          Delete
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete OAuth app "{client.name}"?</AlertDialogTitle>
          <AlertDialogDescription>
            Connections made through it keep working until their token needs a refresh, then fail with connection_error.
            Nobody can connect new accounts through it.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction
            onClick={() => toastOnFailure(oauthClients.delete(client.id), "Could not delete the OAuth app.")}
          >
            Delete OAuth app
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

/** Register (no client) or edit an OAuth app. */
function OAuthClientDialog({ client }: { client?: OAuthClient }) {
  const editing = !!client;
  const initialProvider: ProviderId =
    PROVIDERS.find((p) => p.id === client?.preset)?.id ?? (editing ? "custom" : "github");
  const [open, setOpen] = useState(false);
  const [provider, setProvider] = useState<ProviderId>(initialProvider);
  const [name, setName] = useState(client?.name ?? "github");
  const [clientId, setClientId] = useState(client?.clientId ?? "");
  const [clientSecret, setClientSecret] = useState("");
  const [scopesText, setScopesText] = useState(client?.scopes.join(" ") ?? "");
  const [authUrl, setAuthUrl] = useState(client?.authUrl ?? "");
  const [tokenUrl, setTokenUrl] = useState(client?.tokenUrl ?? "");
  const [baseUrl, setBaseUrl] = useState(client?.baseUrl ?? "");
  const [touched, setTouched] = useState(false);
  const presets = useQuery({ ...presetsQuery, enabled: open });
  const { oauthClients } = useLive();
  const preset = provider === "custom" ? undefined : presets.data?.presets[provider];
  const custom = provider === "custom";

  const problems = {
    name: nameProblem(name),
    clientId: clientId.trim() ? null : "Paste the client ID from the provider.",
    clientSecret: !editing && !clientSecret ? "Paste the client secret from the provider." : null,
    authUrl: custom ? baseUrlProblem(authUrl) : null,
    tokenUrl: custom ? baseUrlProblem(tokenUrl) : null,
    baseUrl: custom ? baseUrlProblem(baseUrl) : null,
  };
  const invalid = Object.values(problems).some(Boolean);

  const save = useMutation({
    mutationFn: async () => {
      const scopes = splitScopes(scopesText);
      const res = await hoard.connectors.putOAuthClient(name, {
        ...(!editing && !custom ? { preset: provider } : {}),
        clientId: clientId.trim(),
        ...(clientSecret ? { clientSecret } : {}),
        // Empty on create = the preset's defaults.
        ...(scopes.length || editing ? { scopes } : {}),
        ...(custom ? { authUrl: authUrl.trim(), tokenUrl: tokenUrl.trim(), baseUrl: baseUrl.trim() } : {}),
      });
      await oauthClients.utils.awaitTxId(res.txid);
    },
    onSuccess: () => {
      toast.success(editing ? `Saved OAuth app ${name}.` : `Registered OAuth app ${name}.`);
      reset(false);
    },
  });

  function reset(next: boolean) {
    setOpen(next);
    if (!next) {
      setProvider(initialProvider);
      setName(client?.name ?? "github");
      setClientId(client?.clientId ?? "");
      setClientSecret("");
      setScopesText(client?.scopes.join(" ") ?? "");
      setAuthUrl(client?.authUrl ?? "");
      setTokenUrl(client?.tokenUrl ?? "");
      setBaseUrl(client?.baseUrl ?? "");
      setTouched(false);
      save.reset();
    }
  }

  function pickProvider(p: ProviderId) {
    setProvider(p);
    setName(p === "custom" ? "" : p);
    setScopesText(p === "custom" ? "" : (presets.data?.presets[p]?.scopes.join(" ") ?? ""));
  }

  const err = (p: string | null) => (touched && p ? <FieldError>{p}</FieldError> : null);
  const callbackUrl = presets.data?.callbackUrl ?? "";

  return (
    <Dialog open={open} onOpenChange={reset}>
      <DialogTrigger asChild>
        {editing ? (
          <Button variant="ghost" size="sm">
            Edit
          </Button>
        ) : (
          <Button variant="outline">
            <Plus />
            Register OAuth app
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{editing ? `Edit OAuth app ${client.name}` : "Register an OAuth app"}</DialogTitle>
          <DialogDescription>
            Create an OAuth app with the provider using the callback URL below, then paste its client ID and secret.
          </DialogDescription>
        </DialogHeader>
        <form
          id="oauth-client"
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            setTouched(true);
            if (!invalid) save.mutate();
          }}
        >
          <FieldGroup>
            {save.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(save.error)}</AlertDescription>
              </Alert>
            ) : null}
            {!editing ? (
              <Field>
                <FieldLabel htmlFor="ocl-provider">Provider</FieldLabel>
                <Select value={provider} onValueChange={(v) => pickProvider(v as ProviderId)}>
                  <SelectTrigger id="ocl-provider" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {PROVIDERS.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {preset?.docs ? (
                  <FieldDescription>
                    <DocsLink href={preset.docs}>How to create a {providerLabel(provider)} OAuth app</DocsLink>
                  </FieldDescription>
                ) : null}
              </Field>
            ) : null}
            <Field>
              <FieldLabel htmlFor="ocl-callback">Callback URL</FieldLabel>
              <div className="flex items-center gap-2">
                <Input id="ocl-callback" readOnly value={callbackUrl} className="font-mono text-xs" />
                <CopyButton text={callbackUrl} disabled={!callbackUrl} />
              </div>
            </Field>
            {!editing ? (
              <Field data-invalid={touched && !!problems.name}>
                <FieldLabel htmlFor="ocl-name">Name</FieldLabel>
                <Input
                  id="ocl-name"
                  value={name}
                  spellCheck={false}
                  aria-invalid={touched && !!problems.name}
                  onChange={(e) => setName(e.target.value.toLowerCase())}
                />
                {err(problems.name) ?? <FieldDescription>Members pick the OAuth app by this name.</FieldDescription>}
              </Field>
            ) : null}
            <Field data-invalid={touched && !!problems.clientId}>
              <FieldLabel htmlFor="ocl-id">Client ID</FieldLabel>
              <Input
                id="ocl-id"
                value={clientId}
                spellCheck={false}
                autoComplete="off"
                aria-invalid={touched && !!problems.clientId}
                onChange={(e) => setClientId(e.target.value)}
              />
              {err(problems.clientId)}
            </Field>
            <Field data-invalid={touched && !!problems.clientSecret}>
              <FieldLabel htmlFor="ocl-secret">Client secret</FieldLabel>
              <Input
                id="ocl-secret"
                type="password"
                autoComplete="off"
                value={clientSecret}
                placeholder={editing ? "Leave empty to keep the stored secret" : undefined}
                aria-invalid={touched && !!problems.clientSecret}
                onChange={(e) => setClientSecret(e.target.value)}
              />
              {err(problems.clientSecret) ?? <FieldDescription>Stored encrypted, never shown again.</FieldDescription>}
            </Field>
            {custom ? (
              <>
                <Field data-invalid={touched && !!problems.authUrl}>
                  <FieldLabel htmlFor="ocl-auth">Authorize URL</FieldLabel>
                  <Input
                    id="ocl-auth"
                    type="url"
                    value={authUrl}
                    spellCheck={false}
                    placeholder="https://provider.example/oauth/authorize"
                    onChange={(e) => setAuthUrl(e.target.value)}
                  />
                  {err(problems.authUrl)}
                </Field>
                <Field data-invalid={touched && !!problems.tokenUrl}>
                  <FieldLabel htmlFor="ocl-token">Token URL</FieldLabel>
                  <Input
                    id="ocl-token"
                    type="url"
                    value={tokenUrl}
                    spellCheck={false}
                    placeholder="https://provider.example/oauth/token"
                    onChange={(e) => setTokenUrl(e.target.value)}
                  />
                  {err(problems.tokenUrl)}
                </Field>
                <Field data-invalid={touched && !!problems.baseUrl}>
                  <FieldLabel htmlFor="ocl-base">API base URL</FieldLabel>
                  <Input
                    id="ocl-base"
                    type="url"
                    value={baseUrl}
                    spellCheck={false}
                    placeholder="https://api.provider.example"
                    onChange={(e) => setBaseUrl(e.target.value)}
                  />
                  {err(problems.baseUrl)}
                </Field>
              </>
            ) : null}
            <Field>
              <FieldLabel htmlFor="ocl-scopes">Default scopes</FieldLabel>
              <Input
                id="ocl-scopes"
                value={scopesText}
                spellCheck={false}
                placeholder={preset?.scopes.join(" ")}
                onChange={(e) => setScopesText(e.target.value)}
              />
              <FieldDescription>Space-separated. A connection can ask for others.</FieldDescription>
            </Field>
          </FieldGroup>
        </form>
        <DialogFooter>
          <Button type="submit" form="oauth-client" disabled={save.isPending}>
            {save.isPending ? "Saving…" : editing ? "Save" : "Register"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
