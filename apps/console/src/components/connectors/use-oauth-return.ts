import { useEffect, useRef } from "react";
import { toast } from "sonner";

import type { OAuthReturn } from "@/lib/connectors";

/**
 * The OAuth callback sends the browser back with ?connection&status&error.
 * Say how it went once, then drop the query so a reload doesn't repeat it.
 */
export function useOAuthReturn(search: OAuthReturn, clear: () => void) {
  const shown = useRef(false);
  useEffect(() => {
    if (!search.status || shown.current) return;
    shown.current = true;
    const what = search.connection ?? "The connection";
    if (search.status === "connected") toast.success(`Connected ${what}.`);
    else toast.error(`Connecting ${what} failed${search.error ? `: ${search.error}` : "."}`);
    clear();
  }, [search, clear]);
}
