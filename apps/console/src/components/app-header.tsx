import type { Me } from "@hoard/sdk";
import { BrandMark } from "@hoard/ui/components/brand-mark";
import { ThemeToggle } from "@hoard/ui/components/theme-toggle";
import { Button } from "@hoard/ui/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@hoard/ui/components/ui/dropdown-menu";
import { cn } from "@hoard/ui/lib/utils";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { ChevronsUpDown, FolderUp, KeyRound, LogOut, Settings, Shield, Users } from "lucide-react";

import { OrgSwitcher } from "@/components/org-switcher";
import { hoard, principalChanged } from "@/lib/hoard";

const NAV = [
  { title: "Files", to: "/app", icon: FolderUp, exact: true },
  { title: "Members", to: "/app/members", icon: Users, exact: false },
  { title: "API keys", to: "/app/api-keys", icon: KeyRound, exact: false },
  { title: "Settings", to: "/app/settings", icon: Settings, exact: false },
] as const;

export function AppHeader({ me }: { me: Me }) {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const signOut = useMutation({
    mutationFn: () => hoard.auth.signOut(),
    onSettled: async () => {
      await principalChanged(queryClient);
      await navigate({ to: "/sign-in" });
    },
  });

  const user = me.user;

  return (
    <header className="sticky top-0 z-30 flex h-14 shrink-0 items-center gap-2 border-b bg-background/90 px-4 backdrop-blur-md">
      <Link
        to="/app"
        className="flex shrink-0 items-center gap-2 rounded-md pr-1 font-semibold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <BrandMark className="size-6" />
        <span className="hidden sm:inline">Hoard</span>
      </Link>

      <OrgSwitcher me={me} />

      <nav className="ml-1 flex items-center gap-0.5 overflow-x-auto" aria-label="Console navigation">
        {NAV.map((item) => {
          const active = item.exact
            ? pathname === item.to || pathname === `${item.to}/`
            : pathname === item.to || pathname.startsWith(`${item.to}/`);
          return (
            <Link
              key={item.to}
              to={item.to}
              aria-current={active ? "page" : undefined}
              className={cn(
                "relative flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-sm font-medium transition-colors",
                active ? "text-foreground" : "text-muted-foreground hover:text-foreground",
              )}
            >
              <item.icon className={cn("size-4", active && "text-primary")} />
              <span className="hidden md:inline">{item.title}</span>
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

      <div className="ml-auto flex shrink-0 items-center gap-1.5">
        {user?.platformAdmin ? (
          <Button asChild variant="ghost" size="sm" className="hidden sm:inline-flex">
            <a href="/admin/">
              <Shield className="size-3.5" />
              Admin
            </a>
          </Button>
        ) : null}
        <ThemeToggle className="size-8" />
        {user ? (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="sm" aria-label="Account menu" className="gap-1.5 px-2">
                <span className="flex size-6 items-center justify-center rounded-full bg-primary/15 text-xs font-semibold text-primary">
                  {user.name.slice(0, 1).toUpperCase()}
                </span>
                <span className="hidden max-w-28 truncate text-xs sm:inline">{user.name}</span>
                <ChevronsUpDown className="size-3.5 text-muted-foreground" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-52">
              <DropdownMenuLabel className="font-normal">
                <div className="truncate text-sm font-medium">{user.name}</div>
                <div className="truncate text-xs text-muted-foreground">{user.email}</div>
              </DropdownMenuLabel>
              <DropdownMenuSeparator />
              {user.platformAdmin ? (
                <DropdownMenuItem asChild className="sm:hidden">
                  <a href="/admin/">
                    <Shield />
                    Admin panel
                  </a>
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem disabled={signOut.isPending} onSelect={() => signOut.mutate()}>
                <LogOut />
                Sign out
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ) : null}
      </div>
    </header>
  );
}
