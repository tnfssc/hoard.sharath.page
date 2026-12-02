import type { ConnectionAuth, ConnectionScope, OAuthClient } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import { Alert, AlertDescription, AlertTitle } from "@hoard/ui/components/ui/alert";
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
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { Label } from "@hoard/ui/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@hoard/ui/components/ui/radio-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@hoard/ui/components/ui/select";
import { humanError } from "@hoard/ui/lib/human-error";
import { useLiveQuery } from "@tanstack/react-db";
import { useMutation } from "@tanstack/react-query";
import { useRouterState } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useState } from "react";

import { baseUrlProblem, headerProblem, nameProblem, providerLabel, splitScopes } from "@/lib/connectors";
import { hoard } from "@/lib/hoard";
import { useLive } from "@/lib/live";

type Kind = "secret" | "oauth2" | "composio";
type AuthType = ConnectionAuth["type"];

/**
 * Creates an org connection (admins) or one in the caller's own account.
 * Secret connections are request/response: the value goes to the server once
 * and the dialog then shows only the ref to put in hoard.json. OAuth
 * connections are created pending and the browser goes to the provider.
 */
export function CreateConnectionDialog({ scope }: { scope: ConnectionScope }) {
  const [open, setOpen] = useState(false);
  const [kind, setKind] = useState<Kind>("secret");
  const [name, setName] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [authType, setAuthType] = useState<AuthType>("bearer");
  const [header, setHeader] = useState("X-Api-Key");
  const [prefix, setPrefix] = useState("");
  const [username, setUsername] = useState("");
  const [secret, setSecret] = useState("");
  const [clientName, setClientName] = useState("");
  const [scopesText, setScopesText] = useState("");
  const [touched, setTouched] = useState(false);
  const [savedRef, setSavedRef] = useState<string | null>(null);
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const { connections, oauthClients } = useLive();
  const clients = useLiveQuery((q) => q.from({ c: oauthClients }).orderBy(({ c }) => c.name, "asc"));
  const client: OAuthClient | undefined = clients.data?.find((c) => c.name === clientName);

  const problems = {
    name: nameProblem(name),
    baseUrl:
      kind === "secret" ? baseUrlProblem(baseUrl) : kind === "oauth2" && baseUrl ? baseUrlProblem(baseUrl) : null,
    header: kind === "secret" && authType === "header" ? headerProblem(header) : null,
    secret:
      kind === "secret" && secret === ""
        ? "Paste the API key or token."
        : kind === "composio" && secret === ""
          ? "Paste the Composio project API key."
          : null,
    client: kind === "oauth2" && !client ? "Pick an OAuth app." : null,
  };
  const invalid = Object.values(problems).some(Boolean);
  const ref = `${scope}:${name || "<name>"}`;

  const create = useMutation({
    mutationFn: async () => {
      if (kind === "composio") {
        const res = await hoard.connectors.createConnection({ name, scope, kind, secret });
        await connections.utils.awaitTxId(res.txid);
        return res;
      }
      if (kind === "secret") {
        const auth: ConnectionAuth =
          authType === "header"
            ? { type: "header", header, prefix }
            : authType === "basic"
              ? { type: "basic", username }
              : { type: "bearer" };
        const res = await hoard.connectors.createConnection({
          name,
          scope,
          kind,
          baseUrl: baseUrl.trim(),
          secret,
          auth,
        });
        await connections.utils.awaitTxId(res.txid);
        return res;
      }
      const scopes = splitScopes(scopesText);
      return hoard.connectors.createConnection({
        name,
        scope,
        kind,
        oauthClient: clientName,
        ...(baseUrl.trim() ? { baseUrl: baseUrl.trim() } : {}),
        ...(scopes.length ? { scopes } : {}),
        returnTo: pathname,
      });
    },
    onSuccess: (res) => {
      // The value is gone from the page; only the ref stays.
      setSecret("");
      if (res.authorizeUrl) window.location.assign(res.authorizeUrl);
      else setSavedRef(res.connection.ref);
    },
  });

  function reset(next: boolean) {
    setOpen(next);
    if (!next) {
      setKind("secret");
      setName("");
      setBaseUrl("");
      setAuthType("bearer");
      setHeader("X-Api-Key");
      setPrefix("");
      setUsername("");
      setSecret("");
      setClientName("");
      setScopesText("");
      setTouched(false);
      setSavedRef(null);
      create.reset();
    }
  }

  function pickClient(n: string) {
    setClientName(n);
    if (!name) setName(n);
  }

  const err = (p: string | null) => (touched && p ? <FieldError>{p}</FieldError> : null);
  const snippet = savedRef ? `"connectors": { "${savedRef.split(":")[1]}": { "connection": "${savedRef}" } }` : "";

  return (
    <Dialog open={open} onOpenChange={reset}>
      <DialogTrigger asChild>
        <Button>
          <Plus />
          New connection
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {savedRef ? "Connection saved" : scope === "org" ? "New org connection" : "Connect your account"}
          </DialogTitle>
          <DialogDescription>
            {savedRef
              ? "Reference it from an app's hoard.json."
              : scope === "org"
                ? "Every app in this organization can use it once its hoard.json declares it."
                : "Only apps you deploy can use it, and only while you are in this organization."}
          </DialogDescription>
        </DialogHeader>
        {savedRef ? (
          <div className="space-y-3">
            <Alert>
              <AlertTitle>The secret won't be shown again</AlertTitle>
              <AlertDescription>
                Hoard stores it encrypted and only attaches it to outgoing calls. Nobody can read it back: not you, not
                admins, not functions. Replace it if it leaks.
              </AlertDescription>
            </Alert>
            <div className="flex items-center gap-2">
              <Input readOnly value={snippet} className="font-mono text-xs" aria-label="hoard.json binding" />
              <CopyButton text={snippet} />
            </div>
            {kind === "composio" ? (
              <p className="text-sm text-muted-foreground">
                Calls act as one Composio user per app. Add <code>"as": "viewer"</code> to act as each signed-in visitor
                of a protected app instead; visitors connect their own accounts through Composio connect links.
              </p>
            ) : null}
          </div>
        ) : (
          <form
            id="create-connection"
            noValidate
            onSubmit={(e) => {
              e.preventDefault();
              setTouched(true);
              if (!invalid) create.mutate();
            }}
          >
            <FieldGroup>
              {create.isError ? (
                <Alert variant="destructive">
                  <AlertDescription>{humanError(create.error)}</AlertDescription>
                </Alert>
              ) : null}
              <FieldSet>
                <FieldLegend variant="label">Credential</FieldLegend>
                <RadioGroup value={kind} onValueChange={(v) => setKind(v as Kind)} className="grid-cols-2">
                  <Label
                    htmlFor="conn-kind-secret"
                    className="flex items-start gap-3 rounded-md border p-3 font-normal"
                  >
                    <RadioGroupItem value="secret" id="conn-kind-secret" className="mt-0.5" />
                    <span className="grid gap-0.5">
                      <span className="font-medium">API key or token</span>
                      <span className="text-xs text-muted-foreground">Paste a key, PAT or bot token.</span>
                    </span>
                  </Label>
                  <Label
                    htmlFor="conn-kind-composio"
                    className="flex items-start gap-3 rounded-md border p-3 font-normal"
                  >
                    <RadioGroupItem value="composio" id="conn-kind-composio" className="mt-0.5" />
                    <span className="grid gap-0.5">
                      <span className="font-medium">Composio</span>
                      <span className="text-xs text-muted-foreground">
                        GitHub, Slack, Gmail… through your Composio project.
                      </span>
                    </span>
                  </Label>
                  <Label
                    htmlFor="conn-kind-oauth2"
                    className="flex items-start gap-3 rounded-md border p-3 font-normal has-[[data-disabled]]:opacity-60"
                  >
                    <RadioGroupItem
                      value="oauth2"
                      id="conn-kind-oauth2"
                      className="mt-0.5"
                      disabled={!clients.data?.length}
                    />
                    <span className="grid gap-0.5">
                      <span className="font-medium">Sign in with OAuth</span>
                      <span className="text-xs text-muted-foreground">
                        {clients.data?.length
                          ? "GitHub, Slack, Linear, Google…"
                          : "An org admin registers an OAuth app first."}
                      </span>
                    </span>
                  </Label>
                </RadioGroup>
              </FieldSet>

              {kind === "oauth2" ? (
                <Field data-invalid={touched && !!problems.client}>
                  <FieldLabel htmlFor="conn-client">OAuth app</FieldLabel>
                  <Select value={clientName} onValueChange={pickClient}>
                    <SelectTrigger id="conn-client" className="w-full">
                      <SelectValue placeholder="Pick a provider" />
                    </SelectTrigger>
                    <SelectContent>
                      {(clients.data ?? []).map((c) => (
                        <SelectItem key={c.id} value={c.name}>
                          {c.name} ({providerLabel(c.preset)})
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {err(problems.client)}
                </Field>
              ) : null}

              <Field data-invalid={touched && !!problems.name}>
                <FieldLabel htmlFor="conn-name">Name</FieldLabel>
                <Input
                  id="conn-name"
                  value={name}
                  placeholder={kind === "oauth2" ? "github" : kind === "composio" ? "composio" : "linear-main"}
                  spellCheck={false}
                  autoComplete="off"
                  aria-invalid={touched && !!problems.name}
                  onChange={(e) => setName(e.target.value.toLowerCase())}
                />
                {err(problems.name) ?? (
                  <FieldDescription>
                    Apps reference it as <code>{ref}</code>.
                  </FieldDescription>
                )}
              </Field>

              {kind === "composio" ? (
                <Field data-invalid={touched && !!problems.secret}>
                  <FieldLabel htmlFor="conn-composio-key">Composio API key</FieldLabel>
                  <Input
                    id="conn-composio-key"
                    type="password"
                    autoComplete="off"
                    value={secret}
                    aria-invalid={touched && !!problems.secret}
                    onChange={(e) => setSecret(e.target.value)}
                  />
                  {err(problems.secret) ?? (
                    <FieldDescription>
                      The project API key from the Composio dashboard. Stored encrypted; functions call Composio through
                      hoard and never see it.
                    </FieldDescription>
                  )}
                </Field>
              ) : (
                <Field data-invalid={touched && !!problems.baseUrl}>
                  <FieldLabel htmlFor="conn-base">API base URL{kind === "oauth2" ? " (optional)" : ""}</FieldLabel>
                  <Input
                    id="conn-base"
                    value={baseUrl}
                    type="url"
                    spellCheck={false}
                    placeholder={
                      kind === "oauth2" ? (client?.baseUrl ?? "https://api.github.com") : "https://api.linear.app"
                    }
                    aria-invalid={touched && !!problems.baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                  />
                  {err(problems.baseUrl) ?? (
                    <FieldDescription>Calls can only go to paths under this URL.</FieldDescription>
                  )}
                </Field>
              )}

              {kind === "secret" ? (
                <>
                  <Field>
                    <FieldLabel htmlFor="conn-auth">Send it as</FieldLabel>
                    <Select value={authType} onValueChange={(v) => setAuthType(v as AuthType)}>
                      <SelectTrigger id="conn-auth" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="bearer">Authorization: Bearer &lt;secret&gt;</SelectItem>
                        <SelectItem value="header">A custom header</SelectItem>
                        <SelectItem value="basic">Basic auth (secret is the password)</SelectItem>
                      </SelectContent>
                    </Select>
                  </Field>
                  {authType === "header" ? (
                    <div className="grid grid-cols-2 gap-3">
                      <Field data-invalid={touched && !!problems.header}>
                        <FieldLabel htmlFor="conn-header">Header</FieldLabel>
                        <Input
                          id="conn-header"
                          value={header}
                          spellCheck={false}
                          onChange={(e) => setHeader(e.target.value)}
                        />
                        {err(problems.header)}
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="conn-prefix">Prefix (optional)</FieldLabel>
                        <Input
                          id="conn-prefix"
                          value={prefix}
                          placeholder="Token "
                          spellCheck={false}
                          onChange={(e) => setPrefix(e.target.value)}
                        />
                      </Field>
                    </div>
                  ) : null}
                  {authType === "basic" ? (
                    <Field>
                      <FieldLabel htmlFor="conn-username">Username</FieldLabel>
                      <Input
                        id="conn-username"
                        value={username}
                        autoComplete="off"
                        onChange={(e) => setUsername(e.target.value)}
                      />
                    </Field>
                  ) : null}
                  <Field data-invalid={touched && !!problems.secret}>
                    <FieldLabel htmlFor="conn-secret">Secret</FieldLabel>
                    <Input
                      id="conn-secret"
                      type="password"
                      autoComplete="off"
                      value={secret}
                      aria-invalid={touched && !!problems.secret}
                      onChange={(e) => setSecret(e.target.value)}
                    />
                    {err(problems.secret) ?? (
                      <FieldDescription>Stored encrypted. Hoard never shows it again, to anyone.</FieldDescription>
                    )}
                  </Field>
                </>
              ) : kind === "oauth2" ? (
                <Field>
                  <FieldLabel htmlFor="conn-scopes">Scopes (optional)</FieldLabel>
                  <Input
                    id="conn-scopes"
                    value={scopesText}
                    spellCheck={false}
                    placeholder={client?.scopes.join(" ") || "repo read:user"}
                    onChange={(e) => setScopesText(e.target.value)}
                  />
                  <FieldDescription>Leave empty for the OAuth app's defaults.</FieldDescription>
                </Field>
              ) : null}
            </FieldGroup>
          </form>
        )}
        <DialogFooter>
          {savedRef ? (
            <Button onClick={() => reset(false)}>Done</Button>
          ) : (
            <Button type="submit" form="create-connection" disabled={create.isPending}>
              {create.isPending
                ? kind === "oauth2"
                  ? "Opening provider…"
                  : "Saving…"
                : kind === "oauth2"
                  ? `Connect with ${client ? (client.preset ? providerLabel(client.preset) : client.name) : "OAuth"}`
                  : "Save connection"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
