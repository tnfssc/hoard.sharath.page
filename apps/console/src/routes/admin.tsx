import { BrandMark } from "@/components/brand-mark";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { useSuspenseQuery } from "@tanstack/react-query";
import { Link, Outlet, createFileRoute, redirect, useRouterState } from "@tanstack/react-router";
import { ShieldAlert } from "lucide-react";

import { meQuery } from "@/lib/hoard";

const NAV = [
  { to: "/admin", label: "Overview", exact: true },
  { to: "/admin/users", label: "Users", exact: false },
  { to: "/admin/orgs", label: "Organizations", exact: false },
] as const;

export const Route = createFileRoute("/admin")({
  beforeLoad: async ({ context, location }) => {
    const me = await context.queryClient.ensureQueryData(meQuery);
    if (!me.user) {
      throw redirect({ to: "/sign-in", search: { redirect: location.href } });
    }
  },
  component: AdminLayout,
});

function AdminLayout() {
  const { data: me } = useSuspenseQuery(meQuery);
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  if (!me.user?.platformAdmin) {
    return (
      <div className="flex min-h-svh items-center justify-center p-6">
        <div className="flex flex-col items-center gap-3 text-center">
          <div className="flex size-10 items-center justify-center rounded-full bg-muted">
            <ShieldAlert className="size-5 text-muted-foreground" />
          </div>
          <div className="space-y-1">
            <h1 className="text-2xl font-semibold tracking-tight">Not authorized</h1>
            <p className="text-sm text-muted-foreground">Platform admin access is required to view this page.</p>
          </div>
          <Button asChild variant="outline" size="sm">
            <Link to="/app">Back to console</Link>
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-svh flex-col">
      <header className="sticky top-0 z-30 flex h-14 shrink-0 items-center gap-3 border-b bg-background/90 px-4 backdrop-blur-md">
        <Link
          to="/admin"
          className="flex shrink-0 items-center gap-2 rounded-md text-sm font-semibold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <BrandMark className="size-5" />
          <span className="hidden sm:inline">Hoard Admin</span>
        </Link>
        <nav className="flex items-center gap-1 overflow-x-auto" aria-label="Admin">
          {NAV.map((item) => {
            const active = item.exact ? pathname === "/admin" || pathname === "/admin/" : pathname.startsWith(item.to);
            return (
              <Link
                key={item.to}
                to={item.to}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "relative rounded-md px-2.5 py-1.5 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground",
                  active && "text-foreground",
                )}
              >
                {item.label}
                {active ? (
                  <span
                    aria-hidden="true"
                    style={{ viewTransitionName: "sidebar-pill" }}
                    className="pointer-events-none absolute right-2 -bottom-[11px] left-2 h-0.5 rounded-full bg-primary"
                  />
                ) : null}
              </Link>
            );
          })}
        </nav>
        <div className="ml-auto flex shrink-0 items-center gap-1">
          <ThemeToggle className="size-8" />
          <Button asChild variant="ghost" size="sm">
            <Link to="/app">Console</Link>
          </Button>
        </div>
      </header>
      <main
        id="main-content"
        tabIndex={-1}
        className="mx-auto flex w-full max-w-6xl flex-1 flex-col gap-6 p-4 focus-visible:outline-none md:p-6 content-enter"
      >
        <Outlet />
      </main>
    </div>
  );
}
