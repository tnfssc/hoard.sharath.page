import { BrandMark } from "@hoard/ui/components/brand-mark";
import { ThemeToggle } from "@hoard/ui/components/theme-toggle";
import { Button } from "@hoard/ui/components/ui/button";
import { cn } from "@hoard/ui/lib/utils";
import { Link, useRouterState } from "@tanstack/react-router";

const NAV = [
  { to: "/", label: "Overview" },
  { to: "/users", label: "Users" },
  { to: "/orgs", label: "Organizations" },
] as const;

export function AdminHeader() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  return (
    <header className="flex h-14 shrink-0 items-center gap-3 border-b px-4">
      <Link
        to="/"
        className="flex shrink-0 items-center gap-2 rounded-md text-sm font-semibold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <BrandMark className="size-5" />
        <span className="hidden sm:inline">Hoard Admin</span>
      </Link>
      <nav className="flex items-center gap-1 overflow-x-auto" aria-label="Admin">
        {NAV.map((item) => {
          const active = item.to === "/" ? pathname === "/" : pathname.startsWith(item.to);
          return (
            <Link
              key={item.to}
              to={item.to}
              activeOptions={{ exact: item.to === "/" }}
              className={cn(
                "relative rounded-md px-2.5 py-1.5 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground",
                active && "text-foreground",
              )}
              activeProps={{ "aria-current": "page" }}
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
          <a href="/app">Console</a>
        </Button>
      </div>
    </header>
  );
}
