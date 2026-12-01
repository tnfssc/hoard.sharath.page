import {
  createHoardClient,
  type ApiKey,
  type Invitation,
  type Me,
  type Member,
  type Membership,
  type OrgQuotaRow,
  type UsageRow,
} from "@hoard/sdk";
import { PrincipalScope, createSyncClient } from "@hoard/sync";
import { QueryClient, queryOptions } from "@tanstack/react-query";

/**
 * The console reaches hoard only through the public core API, like any
 * tenant app would. VITE_HOARD_API_URL lets a build point elsewhere once
 * panels live on their own hostnames.
 */
const baseUrl = import.meta.env.VITE_HOARD_API_URL;
export const hoard = createHoardClient({ baseUrl });

export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true } },
});

// Who the caller is stays a plain query; every list is a live collection below.
export const meQuery = queryOptions({ queryKey: ["me"], queryFn: () => hoard.me(), staleTime: 30_000 });
export const configQuery = queryOptions({ queryKey: ["config"], queryFn: () => hoard.config(), staleTime: 60_000 });
export const invitationQuery = (id: string) =>
  queryOptions({ queryKey: ["invitation", id], queryFn: () => hoard.invitations.get(id) });

/**
 * Live collections over the sync feed, one set per principal (user + active
 * org). Mutations apply optimistically and settle once the feed shows the
 * server's txid; a refused write rolls back.
 */
export const live = new PrincipalScope((signal) => {
  const sync = createSyncClient({
    baseUrl,
    signal,
    // The server restarted a feed because the session, org or role changed:
    // re-read who we are so role-gated UI and the principal follow.
    onMustRefetch: (_shape, reason) => {
      if (reason === "scope") void queryClient.invalidateQueries({ queryKey: ["me"] });
    },
  });
  return {
    members: sync.collection<Member>({
      shape: "members",
      getKey: (m) => m.id,
      onUpdate: ({ transaction }) =>
        Promise.all(transaction.mutations.map((m) => hoard.org.setRole(m.original.userId, m.modified.role))),
      onDelete: ({ transaction }) =>
        Promise.all(transaction.mutations.map((m) => hoard.org.removeMember(m.original.userId))),
    }),
    invitations: sync.collection<Invitation>({
      shape: "invitations",
      getKey: (i) => i.id,
      onDelete: ({ transaction }) =>
        Promise.all(transaction.mutations.map((m) => hoard.org.revokeInvitation(m.original.id))),
    }),
    apiKeys: sync.collection<ApiKey>({
      shape: "api_keys",
      getKey: (k) => k.id,
      onDelete: ({ transaction }) =>
        Promise.all(transaction.mutations.map((m) => hoard.org.revokeApiKey(m.original.id))),
    }),
    usage: sync.collection<UsageRow>({ shape: "usage", getKey: (u) => u.orgId }),
    quotas: sync.collection<OrgQuotaRow>({ shape: "org_quotas", getKey: (q) => q.orgId }),
    myOrgs: sync.collection<Membership>({ shape: "my_orgs", getKey: (o) => o.id }),
  };
});

/** Point the live collections at the principal the server reports. */
export function followPrincipal(me: Me) {
  live.transition(me.user?.id, me.activeOrg?.id);
}

/**
 * The tenant lives in the session, so every cached query and collection
 * belongs to the previous principal after sign-in/out or an org switch.
 */
export async function principalChanged(qc: QueryClient) {
  qc.clear();
  followPrincipal(await qc.fetchQuery(meQuery));
}
