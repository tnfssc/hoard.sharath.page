import {
  createHoardClient,
  type ApiKey,
  type FileItem,
  type Invitation,
  type Me,
  type Member,
  type Membership,
  type OrgQuotaRow,
  type UsageRow,
} from "@hoard/sdk";
import { PrincipalScope, createSyncClient } from "@hoard/sync";
import { QueryClient, queryOptions } from "@tanstack/react-query";

const baseUrl = import.meta.env.VITE_HOARD_API_URL;
export const hoard = createHoardClient({ baseUrl });

export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true } },
});

export const meQuery = queryOptions({ queryKey: ["me"], queryFn: () => hoard.me(), staleTime: 30_000 });
export const configQuery = queryOptions({ queryKey: ["config"], queryFn: () => hoard.config(), staleTime: 60_000 });
export const invitationQuery = (id: string) =>
  queryOptions({ queryKey: ["invitation", id], queryFn: () => hoard.invitations.get(id) });

export const live = new PrincipalScope((signal) => {
  const sync = createSyncClient({
    baseUrl,
    signal,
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
    files: sync.collection<FileItem>({
      shape: "files",
      getKey: (f) => f.id,
      onDelete: ({ transaction }) => Promise.all(transaction.mutations.map((m) => hoard.files.delete(m.original.id))),
    }),
  };
});

export function followPrincipal(me: Me) {
  live.transition(me.user?.id, me.activeOrg?.id);
}

export async function principalChanged(qc: QueryClient) {
  qc.clear();
  followPrincipal(await qc.fetchQuery(meQuery));
}
