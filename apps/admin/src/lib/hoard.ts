import { createHoardClient } from "@hoard/sdk";
import { QueryClient, queryOptions } from "@tanstack/react-query";

export const hoard = createHoardClient({ baseUrl: import.meta.env.VITE_HOARD_API_URL });

export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true } },
});

export const meQuery = queryOptions({ queryKey: ["me"], queryFn: () => hoard.me(), staleTime: 30_000 });
export const statsQuery = queryOptions({ queryKey: ["admin", "stats"], queryFn: () => hoard.admin.stats() });
export const adminUsersQuery = queryOptions({ queryKey: ["admin", "users"], queryFn: () => hoard.admin.users() });
export const adminOrgsQuery = queryOptions({ queryKey: ["admin", "orgs"], queryFn: () => hoard.admin.orgs() });

export function signInHref(): string {
  const back = window.location.pathname + window.location.search;
  return `/sign-in?redirect=${encodeURIComponent(back)}`;
}
