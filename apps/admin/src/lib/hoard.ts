import {
  createHoardClient,
  type AdminOrgRow,
  type AdminUser,
  type AppRow,
  type Me,
  type OrgQuotaRow,
} from "@hoard/sdk";
import { PrincipalScope, createSyncClient } from "@hoard/sync";
import { QueryClient, queryOptions } from "@tanstack/react-query";

/** The admin panel uses only the public core API, like any hoard app. */
const baseUrl = import.meta.env.VITE_HOARD_API_URL;
export const hoard = createHoardClient({ baseUrl });

export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1 } },
});

export const meQuery = queryOptions({ queryKey: ["me"], queryFn: () => hoard.me(), staleTime: 30_000 });
export const configQuery = queryOptions({ queryKey: ["config"], queryFn: () => hoard.config(), staleTime: 60_000 });
export const statsQuery = queryOptions({ queryKey: ["admin", "stats"], queryFn: () => hoard.admin.stats() });

/**
 * Live platform-wide collections (platform admins only; the server refuses
 * everyone else). Mutations are optimistic and settle when the feed shows
 * the server's txid.
 */
export const live = new PrincipalScope((signal) => {
  const sync = createSyncClient({
    baseUrl,
    signal,
    // Demoted, banned or signed out elsewhere: re-read who we are.
    onMustRefetch: (_shape, reason) => {
      if (reason === "scope") void queryClient.invalidateQueries({ queryKey: ["me"] });
    },
  });
  return {
    users: sync.collection<AdminUser>({
      shape: "admin_users",
      getKey: (u) => u.id,
      onUpdate: ({ transaction }) =>
        Promise.all(
          transaction.mutations.map(({ original, modified }) => {
            const body: { banned?: boolean; platformAdmin?: boolean } = {};
            if ((original.bannedAt === null) !== (modified.bannedAt === null)) body.banned = modified.bannedAt !== null;
            if (original.platformAdmin !== modified.platformAdmin) body.platformAdmin = modified.platformAdmin;
            return hoard.admin.updateUser(original.id, body);
          }),
        ),
    }),
    orgs: sync.collection<AdminOrgRow>({ shape: "admin_orgs", getKey: (o) => o.id }),
    apps: sync.collection<AppRow>({ shape: "admin_apps", getKey: (a) => a.id }),
    quotas: sync.collection<OrgQuotaRow>({
      shape: "admin_org_quotas",
      getKey: (q) => q.orgId,
      onUpdate: ({ transaction }) =>
        Promise.all(transaction.mutations.map((m) => hoard.admin.setQuota(m.original.orgId, m.modified.overrides))),
    }),
  };
});

/** Point the live collections at the principal the server reports. */
export function followPrincipal(me: Me) {
  live.transition(me.user?.id, null);
}

/** Sign-in lives in the console app; come back here afterwards. */
export function signInHref(): string {
  const back = window.location.pathname + window.location.search;
  return `/sign-in?redirect=${encodeURIComponent(back)}`;
}
