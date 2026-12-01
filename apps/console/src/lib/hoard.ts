import { createHoardClient } from "@hoard/sdk";
import { queryOptions, type QueryClient } from "@tanstack/react-query";

/**
 * The console reaches hoard only through the public core API, like any
 * tenant app would. VITE_HOARD_API_URL lets a build point elsewhere once
 * panels live on their own hostnames.
 */
export const hoard = createHoardClient({ baseUrl: import.meta.env.VITE_HOARD_API_URL });

// Server data lives in TanStack Query for now. Each key is a small function
// so a TanStack DB collection fed by the sync feed can replace it in place.
export const meQuery = queryOptions({ queryKey: ["me"], queryFn: () => hoard.me(), staleTime: 30_000 });
export const configQuery = queryOptions({ queryKey: ["config"], queryFn: () => hoard.config(), staleTime: 60_000 });
export const usageQuery = queryOptions({ queryKey: ["org", "usage"], queryFn: () => hoard.org.usage() });
export const membersQuery = queryOptions({ queryKey: ["org", "members"], queryFn: () => hoard.org.members() });
export const invitationsQuery = queryOptions({
  queryKey: ["org", "invitations"],
  queryFn: () => hoard.org.invitations(),
});
export const apiKeysQuery = queryOptions({ queryKey: ["org", "api-keys"], queryFn: () => hoard.org.apiKeys() });
export const invitationQuery = (id: string) =>
  queryOptions({ queryKey: ["invitation", id], queryFn: () => hoard.invitations.get(id) });

/**
 * The tenant lives in the session, so every cached query belongs to the
 * previous principal after sign-in/out or an org switch. Drop them all.
 */
export async function principalChanged(queryClient: QueryClient) {
  queryClient.clear();
  await queryClient.prefetchQuery(meQuery);
}
