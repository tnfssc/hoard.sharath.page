import { useSyncExternalStore } from "react";

import type { PrincipalScope } from "./principal";

/** The current principal's collections; re-renders when they are replaced. */
export function useCollections<C extends object>(scope: PrincipalScope<C>): C {
  return useSyncExternalStore(scope.subscribe, scope.get, scope.get);
}
