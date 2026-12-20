import type { Me } from "@hoard/sdk";
import { BrandMark } from "@hoard/ui/components/brand-mark";
import { ThemeToggle } from "@hoard/ui/components/theme-toggle";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@hoard/ui/components/ui/dropdown-menu";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  SidebarSeparator,
  useSidebar,
} from "@hoard/ui/components/ui/sidebar";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import {
  Boxes,
  ChevronsUpDown,
  FolderUp,
  KeyRound,
  LayoutDashboard,
  LogOut,
  Plug,
  Settings,
  Shield,
  UserRound,
  Users,
} from "lucide-react";
import { useEffect, useMemo, type MouseEvent } from "react";

import { OrgSwitcher } from "@/components/org-switcher";
import { configQuery, hoard, principalChanged } from "@/lib/hoard";

export function AppSidebar({ me }: { me: Me }) {
  const appsEnabled = useQuery(configQuery).data?.appsEnabled ?? false;
  const navGroups = useMemo(
    () =>
      appsEnabled
        ? [
            {
              label: "Workspace",
              items: [
                { title: "Overview", to: "/app", icon: LayoutDashboard, exact: true },
                { title: "Files", to: "/app/files", icon: FolderUp, exact: false },
                { title: "Apps", to: "/app/apps", icon: Boxes, exact: false },
              ],
            },
            {
              label: "Organization",
              items: [
                { title: "Connectors", to: "/app/connectors", icon: Plug, exact: false },
                { title: "Members", to: "/app/members", icon: Users, exact: false },
                { title: "API keys", to: "/app/api-keys", icon: KeyRound, exact: false },
                { title: "Settings", to: "/app/settings", icon: Settings, exact: false },
              ],
            },
          ]
        : [
            {
              label: "Files",
              items: [{ title: "Uploads", to: "/app", icon: FolderUp, exact: true }],
            },
            {
              label: "Organization",
              items: [
                { title: "Members", to: "/app/members", icon: Users, exact: false },
                { title: "API keys", to: "/app/api-keys", icon: KeyRound, exact: false },
                { title: "Settings", to: "/app/settings", icon: Settings, exact: false },
              ],
            },
          ],
    [appsEnabled],
  );
  const navItems = useMemo(
    () => navGroups.flatMap((g) => [...g.items]).sort((a, b) => b.to.length - a.to.length),
    [navGroups],
  );
  const pathname = useRouterState({ select: (s) => s.location.pathname.replace(/\/$/, "") });
  const activeItem = navItems.find((item) =>
    item.exact ? pathname === item.to : pathname === item.to || pathname.startsWith(`${item.to}/`),
  );
  const { isMobile, setOpenMobile } = useSidebar();

  useEffect(() => {
    if (isMobile) setOpenMobile(false);
  }, [isMobile, pathname, setOpenMobile]);

  function closeMobileNavigation(event: MouseEvent<HTMLAnchorElement>) {
    if (event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
      setOpenMobile(false);
    }
  }

  return (
    <Sidebar collapsible="icon" variant="inset">
      <nav aria-label="Console navigation" className="flex h-full min-h-0 w-full flex-col">
        <SidebarHeader className="gap-3 p-3">
          <Link
            to="/app"
            onClick={closeMobileNavigation}
            className="flex items-center gap-2 rounded-md px-1 font-semibold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-sidebar-ring/50"
          >
            <BrandMark className="size-6" />
            <span className="truncate group-data-[collapsible=icon]:hidden">Hoard</span>
          </Link>
          <OrgSwitcher me={me} />
        </SidebarHeader>

        <SidebarContent>
          {navGroups.map((group) => (
            <SidebarGroup key={group.label} className="py-0">
              <SidebarGroupLabel>{group.label}</SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  {group.items.map((item) => {
                    const isActive = item === activeItem;
                    return (
                      <SidebarMenuItem key={item.to} className="relative">
                        {isActive ? (
                          <span
                            aria-hidden="true"
                            style={{ viewTransitionName: "sidebar-pill" }}
                            className="pointer-events-none absolute inset-y-1 left-0 z-10 w-1 rounded-full bg-primary group-data-[collapsible=icon]:hidden"
                          />
                        ) : null}
                        <SidebarMenuButton asChild isActive={isActive} tooltip={item.title}>
                          <Link to={item.to} onClick={closeMobileNavigation}>
                            <item.icon className={isActive ? "text-primary" : undefined} />
                            <span>{item.title}</span>
                          </Link>
                        </SidebarMenuButton>
                      </SidebarMenuItem>
                    );
                  })}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          ))}
          {me.user?.platformAdmin ? (
            <SidebarGroup className="py-0">
              <SidebarGroupLabel>Platform</SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  <SidebarMenuItem>
                    {/* Separate system app: full page load, not a router link. */}
                    <SidebarMenuButton asChild tooltip="Admin panel">
                      <a href="/admin/">
                        <Shield />
                        <span>Admin panel</span>
                      </a>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          ) : null}
        </SidebarContent>

        <SidebarSeparator className="w-[calc(100%-1rem)]!" />
        <SidebarFooter className="p-3">
          <UserMenu me={me} />
        </SidebarFooter>
        <SidebarRail />
      </nav>
    </Sidebar>
  );
}

function UserMenu({ me }: { me: Me }) {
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
  if (!user) return null;

  return (
    <SidebarMenu>
      <SidebarMenuItem className="flex items-center gap-1">
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg" aria-label="Account menu" className="min-w-0 flex-1">
              <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-muted text-xs font-medium">
                {user.name.slice(0, 1).toUpperCase()}
              </span>
              <span className="grid min-w-0 flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">{user.name}</span>
                <span className="truncate text-xs text-muted-foreground">{user.email}</span>
              </span>
              <ChevronsUpDown className="ml-auto" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="start" className="min-w-56">
            <DropdownMenuLabel className="font-normal">
              <div className="truncate text-sm font-medium">{user.name}</div>
              <div className="truncate text-xs text-muted-foreground">{user.email}</div>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem asChild>
              <Link to="/app/account">
                <UserRound />
                Account
              </Link>
            </DropdownMenuItem>
            <DropdownMenuItem disabled={signOut.isPending} onSelect={() => signOut.mutate()}>
              <LogOut />
              Sign out
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <ThemeToggle className="size-8 shrink-0 group-data-[collapsible=icon]:hidden" />
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
