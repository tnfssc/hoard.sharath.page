import { ChevronDown, CircleAlert, KeyRound, Plus, Trash2, X } from "lucide-react";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { toast } from "sonner";

import { api, humanError, type ApiKey, type ServerConfig, type User } from "./api";
import { BTN_ICON_GHOST, BTN_OUTLINE, BTN_PRIMARY, BrandMark, CopyButton, INPUT_CLASS, InlineConfirm } from "./ui";
import { allowedTtlOptions, cn, formatTtlLabel, relativeTime, withViewTransition } from "./util";

export function AuthView({ config, onSignedIn }: { config: ServerConfig; onSignedIn: () => Promise<void> }) {
  const canSignUp = config.needsBootstrap || config.signupMode === "open";
  const [mode, setMode] = useState<"sign-in" | "sign-up">(config.needsBootstrap ? "sign-up" : "sign-in");
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(() => {
    const params = new URLSearchParams(window.location.search);
    const msg = params.get("auth_error");
    if (msg) {
      params.delete("auth_error");
      const qs = params.toString();
      window.history.replaceState(null, "", window.location.pathname + (qs ? `?${qs}` : ""));
    }
    return msg;
  });

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setPending(true);
    try {
      if (mode === "sign-up") {
        await api.signUp({ name, email, password });
      } else {
        await api.signIn({ email, password });
      }
      await onSignedIn();
    } catch (err) {
      setError(humanError(err, mode === "sign-up" ? "Could not create account." : "Could not sign in."));
    } finally {
      setPending(false);
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-background px-4 py-12">
      <div className="w-full max-w-sm space-y-6">
        <div className="flex flex-col items-center gap-3 text-center">
          <BrandMark className="size-11" />
          <div className="space-y-1">
            <h1 className="text-xl font-semibold tracking-tight">
              {config.needsBootstrap
                ? "Set up your Hoard"
                : mode === "sign-up"
                  ? "Create an account"
                  : "Sign in to Hoard"}
            </h1>
            <p className="text-sm text-muted-foreground">
              {config.needsBootstrap
                ? "Create your account to start dropping videos, photos, and files."
                : "Private file host with instant shareable links."}
            </p>
          </div>
        </div>

        {config.googleEnabled ? (
          <div className="space-y-4 rounded-2xl border bg-card p-6 shadow-sm">
            {error ? (
              <div
                role="alert"
                className="flex items-start gap-2 rounded-xl border border-destructive/40 bg-destructive/10 px-3 py-2.5 text-xs text-destructive"
              >
                <CircleAlert className="mt-0.5 size-3.5 shrink-0" />
                <span>{error}</span>
              </div>
            ) : null}
            <a
              data-btn="true"
              href="/_hoard/api/v1/auth/google/start"
              className={cn(BTN_PRIMARY, "h-10 w-full gap-2.5")}
            >
              <GoogleMark />
              Continue with Google
            </a>
            {!canSignUp ? (
              <p className="text-center text-xs text-muted-foreground">Private instance — sign-ups are closed.</p>
            ) : null}
          </div>
        ) : (
          <form onSubmit={onSubmit} className="space-y-4 rounded-2xl border bg-card p-6 shadow-sm">
            {error ? (
              <div
                role="alert"
                className="flex items-start gap-2 rounded-xl border border-destructive/40 bg-destructive/10 px-3 py-2.5 text-xs text-destructive"
              >
                <CircleAlert className="mt-0.5 size-3.5 shrink-0" />
                <span>{error}</span>
              </div>
            ) : null}

            {mode === "sign-up" ? (
              <div className="space-y-1.5">
                <label htmlFor="auth-name" className="text-xs font-medium text-muted-foreground">
                  Name
                </label>
                <input
                  id="auth-name"
                  type="text"
                  required
                  autoComplete="name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="Sharath"
                  className={INPUT_CLASS}
                />
              </div>
            ) : null}

            <div className="space-y-1.5">
              <label htmlFor="auth-email" className="text-xs font-medium text-muted-foreground">
                Email
              </label>
              <input
                id="auth-email"
                type="email"
                required
                autoComplete="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="you@example.com"
                className={INPUT_CLASS}
              />
            </div>

            <div className="space-y-1.5">
              <label htmlFor="auth-password" className="text-xs font-medium text-muted-foreground">
                Password
              </label>
              <input
                id="auth-password"
                type="password"
                required
                minLength={mode === "sign-up" ? 8 : undefined}
                autoComplete={mode === "sign-up" ? "new-password" : "current-password"}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder={mode === "sign-up" ? "At least 8 characters" : "••••••••"}
                className={INPUT_CLASS}
              />
            </div>

            <button type="submit" disabled={pending} className={cn(BTN_PRIMARY, "h-10 w-full")}>
              {pending ? "Working…" : mode === "sign-up" ? "Create account" : "Sign in"}
            </button>

            {canSignUp && !config.needsBootstrap ? (
              <p className="text-center text-xs text-muted-foreground">
                {mode === "sign-in" ? "Need an account? " : "Already have an account? "}
                <button
                  type="button"
                  onClick={() =>
                    withViewTransition(() => {
                      setError(null);
                      setMode(mode === "sign-in" ? "sign-up" : "sign-in");
                    })
                  }
                  className="font-medium text-primary underline-offset-4 hover:underline"
                >
                  {mode === "sign-in" ? "Create one" : "Sign in"}
                </button>
              </p>
            ) : null}
          </form>
        )}
      </div>
    </div>
  );
}

function GoogleMark() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className="size-4 shrink-0">
      <path
        fill="#4285F4"
        d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92c-.26 1.37-1.04 2.53-2.21 3.31v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.09z"
      />
      <path
        fill="#34A853"
        d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z"
      />
      <path
        fill="#FBBC05"
        d="M5.84 14.09c-.22-.66-.35-1.36-.35-2.09s.13-1.43.35-2.09V7.07H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.93l2.85-2.22.81-.62z"
      />
      <path
        fill="#EA4335"
        d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.07l3.66 2.84c.87-2.6 3.3-4.53 6.16-4.53z"
      />
    </svg>
  );
}

export function KeysView() {
  const [keys, setKeys] = useState<ApiKey[]>([]);
  const [loading, setLoading] = useState(true);
  const [name, setName] = useState("");
  const [creating, setCreating] = useState(false);
  const [revealed, setRevealed] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    api
      .listKeys()
      .then((res) => {
        if (!cancelled) setKeys(res.apiKeys);
      })
      .catch((err) => {
        if (!cancelled) toast.error(humanError(err, "Could not load API keys."));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  async function onCreate(e: FormEvent) {
    e.preventDefault();
    if (!name.trim()) return;
    setError(null);
    setCreating(true);
    try {
      const res = await api.createKey(name.trim());
      setName("");
      withViewTransition(() => {
        setRevealed(res.key);
        setKeys((prev) => [res.apiKey, ...prev]);
      });
      toast.success("API key created.");
    } catch (err) {
      setError(humanError(err, "Could not create API key."));
    } finally {
      setCreating(false);
    }
  }

  async function onRevoke(id: string) {
    const prev = keys;
    withViewTransition(() => setKeys((cur) => cur.filter((k) => k.id !== id)));
    try {
      await api.revokeKey(id);
      toast.success("API key revoked.");
    } catch (err) {
      setKeys(prev);
      toast.error(humanError(err, "Could not revoke API key."));
    }
  }

  const origin = typeof window !== "undefined" ? window.location.origin : "https://hoard.example.com";

  return (
    <div className="flex flex-col gap-6">
      <header className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">API keys</h1>
        <p className="text-sm text-muted-foreground">
          Use keys with <code className="font-mono text-xs text-foreground">hoard upload</code>, scripts, or AI agents.
        </p>
      </header>

      <form onSubmit={onCreate} className="flex flex-wrap items-center gap-2 rounded-2xl border bg-card p-4">
        <input
          type="text"
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Key name (e.g. laptop CLI, agent)"
          aria-label="New API key name"
          className={cn(INPUT_CLASS, "min-w-48 flex-1")}
        />
        <button type="submit" disabled={creating || !name.trim()} className={cn(BTN_PRIMARY, "h-9 px-4 text-xs")}>
          <Plus className="size-3.5" />
          {creating ? "Creating…" : "Create key"}
        </button>
        {error ? <p className="w-full text-xs text-destructive">{error}</p> : null}
      </form>

      {revealed ? (
        <div className="space-y-3 rounded-2xl border border-primary/50 bg-accent/40 p-4">
          <div className="flex items-start justify-between gap-2">
            <div>
              <p className="text-sm font-semibold">Copy your new API key now</p>
              <p className="text-xs text-muted-foreground">This secret is shown only once.</p>
            </div>
            <button
              type="button"
              aria-label="Dismiss key"
              onClick={() => withViewTransition(() => setRevealed(null))}
              className={BTN_ICON_GHOST}
            >
              <X className="size-3.5" />
            </button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <code className="flex-1 overflow-x-auto rounded-xl border bg-background px-3 py-2 font-mono text-xs">
              {revealed}
            </code>
            <CopyButton text={revealed} label="Copy key" variant="primary" />
          </div>
          <pre className="overflow-x-auto rounded-xl border bg-background/80 p-3 font-mono text-[11px] text-muted-foreground">
            {`hoard login --url ${origin} --token ${revealed}\nhoard upload video.mp4`}
          </pre>
        </div>
      ) : null}

      {loading ? (
        <div className="space-y-2" aria-busy="true">
          {[0, 1].map((i) => (
            <div key={i} className="h-16 animate-pulse rounded-2xl border bg-card/60" />
          ))}
        </div>
      ) : keys.length === 0 ? (
        <div className="flex min-h-36 flex-col items-center justify-center gap-2 rounded-2xl border border-dashed bg-card/30 p-8 text-center">
          <KeyRound className="size-6 text-muted-foreground" />
          <p className="text-sm font-medium">No API keys yet</p>
          <p className="text-xs text-muted-foreground">Create one above to upload from the terminal or agents.</p>
        </div>
      ) : (
        <div className="divide-y rounded-2xl border bg-card">
          {keys.map((k) => (
            <div key={k.id} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3.5">
              <div className="min-w-0 space-y-0.5">
                <div className="flex items-center gap-2">
                  <span className="truncate text-sm font-medium">{k.name}</span>
                  <code className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">
                    {k.prefix}…
                  </code>
                </div>
                <p className="text-xs text-muted-foreground">
                  Created {relativeTime(k.createdAt)} · Last used {relativeTime(k.lastUsedAt)}
                </p>
              </div>
              <InlineConfirm
                confirmLabel="Revoke"
                confirmAriaLabel={`Confirm revoke ${k.name}`}
                onConfirm={() => void onRevoke(k.id)}
              >
                {(arm) => (
                  <button
                    type="button"
                    aria-label={`Revoke ${k.name}`}
                    onClick={arm}
                    className={cn(BTN_OUTLINE, "h-8 hover:border-destructive/50 hover:text-destructive")}
                  >
                    <Trash2 className="size-3.5" />
                    Revoke
                  </button>
                )}
              </InlineConfirm>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export function SettingsView({
  config,
  user,
  onUserUpdated,
}: {
  config: ServerConfig;
  user: User;
  onUserUpdated: (defaultFileTtl: string) => void;
}) {
  const options = useMemo(() => allowedTtlOptions(config), [config]);
  const [ttl, setTtl] = useState(user.defaultFileTtl || "");
  const [saving, setSaving] = useState(false);

  async function onSave(e: FormEvent) {
    e.preventDefault();
    setSaving(true);
    try {
      const res = await api.updateSettings(ttl);
      onUserUpdated(res.defaultFileTtl);
      toast.success("Default expiry saved.");
    } catch (err) {
      toast.error(humanError(err, "Could not save setting."));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <header className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Settings</h1>
        <p className="text-sm text-muted-foreground">Configure default file lifetime for your uploads.</p>
      </header>

      <form onSubmit={onSave} className="max-w-lg space-y-4 rounded-2xl border bg-card p-6">
        <div className="space-y-1.5">
          <label htmlFor="default-ttl" className="text-sm font-medium">
            Default file expiry
          </label>
          <p className="text-xs text-muted-foreground">
            Applied to web and CLI uploads unless you pick a different expiry per file.
          </p>
          <div className="relative mt-2 max-w-xs">
            <select
              id="default-ttl"
              value={ttl}
              onChange={(e) => setTtl(e.target.value)}
              className={cn(INPUT_CLASS, "appearance-none pr-8")}
            >
              <option value="">Server default ({formatTtlLabel(config.defaultFileTtl)})</option>
              {options.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
            <ChevronDown
              className="pointer-events-none absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-muted-foreground"
              aria-hidden="true"
            />
          </div>
        </div>

        <button type="submit" disabled={saving} className={cn(BTN_PRIMARY, "h-9 px-5 text-xs")}>
          {saving ? "Saving…" : "Save"}
        </button>
      </form>
    </div>
  );
}
