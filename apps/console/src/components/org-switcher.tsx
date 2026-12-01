import type { Me } from "@hoard/sdk";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@hoard/ui/components/ui/dropdown-menu";
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem } from "@hoard/ui/components/ui/sidebar";
import { humanError } from "@hoard/ui/lib/human-error";
import { useLiveQuery } from "@tanstack/react-db";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown, Plus } from "lucide-react";
import { toast } from "sonner";

import { hoard, principalChanged } from "@/lib/hoard";
import { useActiveMembership, useLive } from "@/lib/live";

function initials(name: string) {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]?.toUpperCase())
    .join("");
}

/** Own org switcher (replaces Clerk's): the active org lives in the session. */
export function OrgSwitcher({ me }: { me: Me }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const active = useActiveMembership();
  // Live: joining or leaving an org elsewhere shows up here without a reload.
  const { myOrgs } = useLive();
  const orgs = useLiveQuery((q) => q.from({ o: myOrgs }).orderBy(({ o }) => o.name, "asc"));

  const switchOrg = useMutation({
    mutationFn: (orgId: string) => hoard.setActiveOrg(orgId),
    onSuccess: async () => {
      await principalChanged(queryClient);
      await navigate({ to: "/app" });
    },
    onError: (err) => toast.error(humanError(err, "Could not switch organization.")),
  });

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton
              size="lg"
              className="data-[state=open]:bg-sidebar-accent data-[state=open]:text-sidebar-accent-foreground"
              aria-label="Switch organization"
            >
              <span className="flex aspect-square size-8 items-center justify-center rounded-lg bg-sidebar-primary text-xs font-semibold text-sidebar-primary-foreground">
                {active ? initials(active.name) : "?"}
              </span>
              <span className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">{active?.name ?? "No organization"}</span>
                <span className="truncate text-xs text-muted-foreground">
                  {active ? `${active.slug} · ${active.role}` : "Create one to start"}
                </span>
              </span>
              <ChevronsUpDown className="ml-auto" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent className="w-(--radix-dropdown-menu-trigger-width) min-w-56" align="start">
            <DropdownMenuLabel className="text-xs text-muted-foreground">Organizations</DropdownMenuLabel>
            {(orgs.isReady ? orgs.data : me.orgs).map((org) => (
              <DropdownMenuItem
                key={org.id}
                disabled={switchOrg.isPending}
                onSelect={() => {
                  if (org.id !== active?.id) switchOrg.mutate(org.id);
                }}
              >
                <span className="truncate">{org.name}</span>
                {org.id === active?.id ? <Check className="ml-auto" aria-label="Active" /> : null}
              </DropdownMenuItem>
            ))}
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => void navigate({ to: "/app/orgs/new" })}>
              <Plus />
              Create organization
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
