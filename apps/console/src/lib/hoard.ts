import { createHoardClient } from "@/lib/sdk";
import { QueryClient, queryOptions } from "@tanstack/react-query";

export const hoard = createHoardClient({ baseUrl: import.meta.env.VITE_HOARD_API_URL });

export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true } },
});

export const meQuery = queryOptions({ queryKey: ["me"], queryFn: () => hoard.me(), staleTime: 30_000 });
export const configQuery = queryOptions({ queryKey: ["config"], queryFn: () => hoard.config(), staleTime: 60_000 });
export const filesQuery = queryOptions({ queryKey: ["files"], queryFn: () => hoard.files.list() });
export const usageQuery = queryOptions({ queryKey: ["org", "usage"], queryFn: () => hoard.org.usage() });
export const membersQuery = queryOptions({ queryKey: ["org", "members"], queryFn: () => hoard.org.members() });
export const invitationsQuery = queryOptions({
  queryKey: ["org", "invitations"],
  queryFn: () => hoard.org.invitations(),
});
export const apiKeysQuery = queryOptions({ queryKey: ["org", "api-keys"], queryFn: () => hoard.org.apiKeys() });
export const invitationQuery = (id: string) =>
  queryOptions({ queryKey: ["invitation", id], queryFn: () => hoard.invitations.get(id) });

export const statsQuery = queryOptions({ queryKey: ["admin", "stats"], queryFn: () => hoard.admin.stats() });
export const adminUsersQuery = queryOptions({ queryKey: ["admin", "users"], queryFn: () => hoard.admin.users() });
export const adminOrgsQuery = queryOptions({ queryKey: ["admin", "orgs"], queryFn: () => hoard.admin.orgs() });

export async function principalChanged(qc: QueryClient) {
  qc.clear();
  await qc.fetchQuery(meQuery);
}
