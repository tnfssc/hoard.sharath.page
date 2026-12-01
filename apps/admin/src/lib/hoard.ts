import { createHoardClient } from "@hoard/sdk";
import { queryOptions } from "@tanstack/react-query";

/** The admin panel uses only the public core API, like any hoard app. */
export const hoard = createHoardClient({ baseUrl: import.meta.env.VITE_HOARD_API_URL });

export const meQuery = queryOptions({ queryKey: ["me"], queryFn: () => hoard.me(), staleTime: 30_000 });
export const statsQuery = queryOptions({ queryKey: ["admin", "stats"], queryFn: () => hoard.admin.stats() });
export const usersQuery = queryOptions({ queryKey: ["admin", "users"], queryFn: () => hoard.admin.users() });
export const orgsQuery = queryOptions({ queryKey: ["admin", "orgs"], queryFn: () => hoard.admin.orgs() });

/** Sign-in lives in the console app; come back here afterwards. */
export function signInHref(): string {
  const back = window.location.pathname + window.location.search;
  return `/sign-in?redirect=${encodeURIComponent(back)}`;
}
