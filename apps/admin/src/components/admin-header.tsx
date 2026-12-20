import { BrandMark } from "@hoard/ui/components/brand-mark";
import { ThemeToggle } from "@hoard/ui/components/theme-toggle";
import { Button } from "@hoard/ui/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@hoard/ui/components/ui/sheet";
import { cn } from "@hoard/ui/lib/utils";
import { useQuery } from "@tanstack/react-query";
import { Link, useRouterState } from "@tanstack/react-router";
import { Menu } from "lucide-react";
import { useMemo, useState } from "react";

import { configQuery } from "@/lib/hoard";

const ALL_NAV = [
  { to: "/", label: "Overview", appsOnly: false },
  { to: "/users", label: "Users", appsOnly: false },
  { to: "/orgs", label: "Organizations", appsOnly: false },
  { to: "/apps", label: "Apps", appsOnly: true },
] as const;

const navLinkClass =
  "rounded-md px-2.5 py-1 text-sm font-medium text-muted-foreground transition-[color,background-color] duration-[var(--dur-instant)] ease-[var(--ease)] hover:text-foreground";

export function AdminHeader() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const appsEnabled = useQuery(configQuery).data?.appsEnabled ?? false;
  const nav = useMemo(() => ALL_NAV.filter((item) => !item.appsOnly || appsEnabled), [appsEnabled]);
  const [mobileOpen, setMobileOpen] = useState(false);

  return (
    <header className="flex h-14 shrink-0 items-center gap-2 border-b px-4">
      <Link
        to="/"
        className="flex items-center gap-2 rounded-md text-sm font-semibold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <BrandMark className="size-5" />
        Hoard Admin
      </Link>
      <nav className="ml-4 hidden items-center gap-1 sm:flex" aria-label="Admin">
        {nav.map((item) => {
          const active = item.to === "/" ? pathname === "/" : pathname.startsWith(item.to);
          return (
            <Link
              key={item.to}
              to={item.to}
              activeOptions={{ exact: item.to === "/" }}
              className={cn(navLinkClass, "relative py-1.5 data-[status=active]:text-foreground")}
              activeProps={{ "data-status": "active", "aria-current": "page" }}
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
      <div className="ml-auto flex items-center gap-1">
        <ThemeToggle className="size-8" />
        {/* The console is a separate system app: plain link, full page load. */}
        <Button asChild variant="ghost" size="sm">
          <a href="/app">Back to console</a>
        </Button>
        <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
          <SheetTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="sm:hidden"
              aria-label="Open admin navigation"
            >
              <Menu aria-hidden="true" />
            </Button>
          </SheetTrigger>
          <SheetContent side="right" className="w-72">
            <SheetHeader>
              <SheetTitle>Admin navigation</SheetTitle>
              <SheetDescription>Users, organizations and quotas.</SheetDescription>
            </SheetHeader>
            <nav className="flex flex-col gap-1 px-3" aria-label="Admin">
              {nav.map((item) => {
                const active = item.to === "/" ? pathname === "/" : pathname.startsWith(item.to);
                return (
                  <Link
                    key={item.to}
                    to={item.to}
                    aria-current={active ? "page" : undefined}
                    className={cn(
                      "rounded-md px-3 py-2 text-sm font-medium outline-none hover:bg-muted focus-visible:ring-[3px] focus-visible:ring-ring/50",
                      active ? "bg-muted text-foreground" : "text-muted-foreground",
                    )}
                    onClick={() => setMobileOpen(false)}
                  >
                    {item.label}
                  </Link>
                );
              })}
            </nav>
          </SheetContent>
        </Sheet>
      </div>
    </header>
  );
}
