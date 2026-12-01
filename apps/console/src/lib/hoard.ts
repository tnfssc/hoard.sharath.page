import {
  createHoardClient,
  type ApiKey,
  type AppRow,
  type Connection,
  type Deployment,
  type Invitation,
  type Me,
  type Member,
  type Membership,
  type OAuthClient,
  type OrgQuotaRow,
  type TxResult,
  type UsageDailyRow,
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
export const orgPolicyQuery = queryOptions({
  queryKey: ["org-access-policy"],
  queryFn: () => hoard.access.orgPolicy(),
});
// App sessions have no sync shape (expiry is no write); refetched on focus.
export const appSessionsQuery = queryOptions({ queryKey: ["access-sessions"], queryFn: () => hoard.access.sessions() });
export const presetsQuery = queryOptions({
  queryKey: ["connector-presets"],
  queryFn: () => hoard.connectors.presets(),
  staleTime: Infinity,
});
/**
 * An app's hoard.json bindings, resolved. The key carries what the answer
 * depends on that the console sees live (active deployment, policy,
 * connections), so a change there refetches it.
 */
export const appConnectorsQuery = (appId: string, depends: string) =>
  queryOptions({ queryKey: ["app-connectors", appId, depends], queryFn: () => hoard.connectors.appStatus(appId) });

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
    apps: sync.collection<AppRow>({
      shape: "apps",
      getKey: (a) => a.id,
      // Rollback (activeDeploymentId), access policy, rename and the logs toggle are each
      // known client-side, so they apply now and settle on the feed.
      onUpdate: ({ transaction }) =>
        Promise.all(
          transaction.mutations.flatMap(({ original: o, modified: m }) => {
            const calls: Promise<TxResult>[] = [];
            if (m.activeDeploymentId && m.activeDeploymentId !== o.activeDeploymentId) {
              calls.push(hoard.apps.rollback(o.id, m.activeDeploymentId));
            }
            if (JSON.stringify(m.accessPolicy) !== JSON.stringify(o.accessPolicy)) {
              calls.push(hoard.apps.setAccess(o.id, m.accessPolicy));
            }
            if (m.name !== o.name) calls.push(hoard.apps.rename(o.id, m.name));
            if (m.logsEnabled !== o.logsEnabled) calls.push(hoard.apps.setLogsEnabled(o.id, m.logsEnabled));
            return calls;
          }),
        ),
      onDelete: ({ transaction }) => Promise.all(transaction.mutations.map((m) => hoard.apps.delete(m.original.id))),
    }),
    deployments: sync.collection<Deployment>({ shape: "deployments", getKey: (d) => d.id }),
    usageDaily: sync.collection<UsageDailyRow>({ shape: "usage_daily", getKey: (u) => `${u.appId}/${u.day}` }),
    // Metadata only: secrets are write-only and never on the feed.
    connections: sync.collection<Connection>({
      shape: "connections",
      getKey: (c) => c.id,
      onDelete: ({ transaction }) =>
        Promise.all(transaction.mutations.map((m) => hoard.connectors.deleteConnection(m.original.id))),
    }),
    oauthClients: sync.collection<OAuthClient>({
      shape: "oauth_clients",
      getKey: (c) => c.id,
      onDelete: ({ transaction }) =>
        Promise.all(transaction.mutations.map((m) => hoard.connectors.deleteOAuthClient(m.original.name))),
    }),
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
