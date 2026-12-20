import type { Me } from "@hoard/sdk";
import { Button } from "@hoard/ui/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@hoard/ui/components/ui/dropdown-menu";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown, Plus } from "lucide-react";
import { toast } from "sonner";

import { hoard, principalChanged } from "@/lib/hoard";

export function OrgSwitcher({ me }: { me: Me }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const active = me.activeOrg;

  const switchOrg = useMutation({
    mutationFn: (orgId: string) => hoard.setActiveOrg(orgId),
    onSuccess: async () => {
      await principalChanged(queryClient);
      await navigate({ to: "/app" });
    },
    onError: (err) => toast.error(humanError(err, "Could not switch organization.")),
  });

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="outline"
          size="sm"
          aria-label="Switch organization"
          className="h-8 max-w-44 gap-1.5 rounded-lg border-border/70 bg-card/60 px-2.5 text-xs font-medium"
        >
          <span className="truncate">{active?.name ?? "No organization"}</span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="min-w-52" align="start">
        <DropdownMenuLabel className="text-xs text-muted-foreground">Organizations</DropdownMenuLabel>
        {me.orgs.map((org) => (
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
  );
}
