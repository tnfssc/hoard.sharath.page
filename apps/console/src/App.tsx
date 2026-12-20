import { FolderUp, KeyRound, LogOut, Settings } from "lucide-react";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { api, humanError, type Me, type ServerConfig } from "./api";
import { FilesView } from "./FilesView";
import { AuthView, KeysView, SettingsView } from "./Panels";
import { BTN_GHOST, BTN_ICON_GHOST, BrandMark, ThemeToggle } from "./ui";
import { cn, withViewTransition } from "./util";

type Tab = "files" | "keys" | "settings";

const TABS: readonly { id: Tab; path: string; label: string; icon: typeof FolderUp }[] = [
  { id: "files", path: "/", label: "Files", icon: FolderUp },
  { id: "keys", path: "/keys", label: "API keys", icon: KeyRound },
  { id: "settings", path: "/settings", label: "Settings", icon: Settings },
];

function tabFromPath(pathname: string): Tab {
  if (pathname.startsWith("/keys") || pathname.startsWith("/app/api-keys")) return "keys";
  if (pathname.startsWith("/settings") || pathname.startsWith("/app/settings")) return "settings";
  return "files";
}

export function App() {
  const [config, setConfig] = useState<ServerConfig | null>(null);
  const [me, setMe] = useState<Me | null>(null);
  const [tab, setTab] = useState<Tab>(() => tabFromPath(window.location.pathname));
  const [bootError, setBootError] = useState<string | null>(null);
  const [signingOut, setSigningOut] = useState(false);

  const [reloadTick, setReloadTick] = useState(0);

  useEffect(() => {
    let cancelled = false;
    Promise.all([api.config(), api.me()])
      .then(([cfg, session]) => {
        if (cancelled) return;
        setConfig(cfg);
        setMe(session);
        setBootError(null);
      })
      .catch((err) => {
        if (!cancelled) setBootError(humanError(err, "Could not reach Hoard server."));
      });
    return () => {
      cancelled = true;
    };
  }, [reloadTick]);

  useEffect(() => {
    const onPop = () => withViewTransition(() => setTab(tabFromPath(window.location.pathname)));
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);

  function go(next: Tab) {
    if (next === tab) return;
    const fromIdx = TABS.findIndex((t) => t.id === tab);
    const toIdx = TABS.findIndex((t) => t.id === next);
    const dir = toIdx > fromIdx ? "forward" : "back";
    const target = TABS[toIdx]?.path ?? "/";
    window.history.pushState(null, "", target);
    withViewTransition(() => setTab(next), dir);
  }

  async function onSignOut() {
    setSigningOut(true);
    try {
      await api.signOut();
      const cfg = await api.config();
      withViewTransition(() => {
        setConfig(cfg);
        setMe({ user: null });
        setTab("files");
      });
      window.history.replaceState(null, "", "/");
    } catch (err) {
      toast.error(humanError(err, "Could not sign out."));
    } finally {
      setSigningOut(false);
    }
  }

  if (bootError) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3 p-6 text-center">
        <BrandMark className="size-10" />
        <p className="text-sm text-destructive">{bootError}</p>
        <button type="button" onClick={() => setReloadTick((n) => n + 1)} className={BTN_GHOST}>
          Retry
        </button>
      </div>
    );
  }

  if (!config || !me) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background" aria-busy="true">
        <BrandMark className="size-9 animate-pulse" />
      </div>
    );
  }

  if (!me.user) {
    return (
      <AuthView
        config={config}
        onSignedIn={async () => {
          const [cfg, session] = await Promise.all([api.config(), api.me()]);
          withViewTransition(() => {
            setConfig(cfg);
            setMe(session);
            setTab("files");
          });
          window.history.replaceState(null, "", "/");
        }}
      />
    );
  }

  const user = me.user;

  return (
    <div className="flex min-h-screen flex-col bg-background">
      <header className="sticky top-0 z-30 flex h-14 shrink-0 items-center gap-2 border-b bg-background/90 px-4 backdrop-blur-md">
        <button
          type="button"
          onClick={() => go("files")}
          className="flex shrink-0 items-center gap-2 rounded-lg pr-1 font-semibold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <BrandMark className="size-6" />
          <span className="hidden sm:inline">Hoard</span>
        </button>

        <nav className="ml-2 flex items-center gap-0.5" aria-label="Primary navigation">
          {TABS.map((item) => {
            const active = tab === item.id;
            const Icon = item.icon;
            return (
              <button
                key={item.id}
                type="button"
                aria-current={active ? "page" : undefined}
                onClick={() => go(item.id)}
                className={cn(
                  "relative flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-sm font-medium",
                  active ? "text-foreground" : "text-muted-foreground hover:text-foreground",
                )}
              >
                <Icon className={cn("size-4", active && "text-primary")} />
                <span className="hidden sm:inline">{item.label}</span>
                {active ? (
                  <span
                    aria-hidden="true"
                    style={{ viewTransitionName: "nav-pill" }}
                    className="pointer-events-none absolute right-2 -bottom-[11px] left-2 h-0.5 rounded-full bg-primary"
                  />
                ) : null}
              </button>
            );
          })}
        </nav>

        <div className="ml-auto flex shrink-0 items-center gap-1.5">
          <ThemeToggle />
          <span className="hidden items-center gap-1.5 rounded-full border bg-card/70 py-1 pr-2.5 pl-1.5 text-xs sm:inline-flex">
            <span className="flex size-5 items-center justify-center rounded-full bg-primary/15 text-[11px] font-semibold text-primary">
              {user.name.slice(0, 1).toUpperCase()}
            </span>
            <span className="max-w-28 truncate text-muted-foreground">{user.name}</span>
          </span>
          <button
            type="button"
            disabled={signingOut}
            onClick={() => void onSignOut()}
            aria-label="Sign out"
            title="Sign out"
            className={BTN_ICON_GHOST}
          >
            <LogOut className="size-4" />
          </button>
        </div>
      </header>

      <main id="main-content" className="mx-auto w-full max-w-5xl flex-1 px-4 py-6 sm:px-6">
        {tab === "files" ? (
          <FilesView config={config} user={user} />
        ) : tab === "keys" ? (
          <KeysView />
        ) : (
          <SettingsView
            config={config}
            user={user}
            onUserUpdated={(defaultFileTtl) =>
              setMe((prev) => (prev?.user ? { ...prev, user: { ...prev.user, defaultFileTtl } } : prev))
            }
          />
        )}
      </main>
    </div>
  );
}
