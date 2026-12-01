import { humanError } from "@hoard/ui/lib/human-error";
import { useCollections } from "@hoard/sync/react";
import { toast } from "sonner";

import { live } from "@/lib/hoard";

/** The current admin's live collections. */
export function useLive() {
  return useCollections(live);
}

/** Toast when an optimistic change is refused; its rollback is automatic. */
export function toastOnFailure(tx: { when: (s: "settled") => Promise<unknown> }, fallback?: string) {
  tx.when("settled").catch((err: unknown) => toast.error(humanError(err, fallback)));
}
