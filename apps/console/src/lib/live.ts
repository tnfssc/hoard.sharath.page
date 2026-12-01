import type { Membership } from "@hoard/sdk";
import { humanError } from "@hoard/ui/lib/human-error";
import { useCollections } from "@hoard/sync/react";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";

import { live, meQuery } from "@/lib/hoard";

/** The current principal's live collections. */
export function useLive() {
  return useCollections(live);
}

/**
 * The active org with the caller's live role: a promotion or demotion by
 * another admin shows without a reload.
 */
export function useActiveMembership(): Membership | null {
  const me = useQuery(meQuery);
  const { myOrgs } = useLive();
  const orgId = me.data?.activeOrg?.id;
  const { data } = useLiveQuery((q) =>
    orgId
      ? q
          .from({ o: myOrgs })
          .where(({ o }) => eq(o.id, orgId))
          .findOne()
      : undefined,
  );
  return data ?? me.data?.activeOrg ?? null;
}

/** Toast when an optimistic change is refused; its rollback is automatic. */
export function toastOnFailure(tx: { when: (s: "settled") => Promise<unknown> }, fallback?: string) {
  tx.when("settled").catch((err: unknown) => toast.error(humanError(err, fallback)));
}
