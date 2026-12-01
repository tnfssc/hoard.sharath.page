import type { AccessPolicy } from "@hoard/sdk";
import { Badge } from "@hoard/ui/components/ui/badge";
import { Globe, ListChecks, Users } from "lucide-react";

import { POLICY_LABEL, policySummary } from "@/lib/apps";

const ICON = { public: Globe, org: Users, allowlist: ListChecks } as const;

/** Who can open an app: icon + words, never color alone. */
export function AccessBadge({ policy }: { policy: AccessPolicy }) {
  const Icon = ICON[policy.mode] ?? Users;
  return (
    <Badge variant={policy.mode === "public" ? "outline" : "secondary"} title={policySummary(policy)}>
      <Icon aria-hidden />
      {POLICY_LABEL[policy.mode] ?? policy.mode}
    </Badge>
  );
}
