import { Card, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { formatBytes, formatNumber } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";

import { configQuery, statsQuery } from "@/lib/hoard";

export const Route = createFileRoute("/")({
  component: Overview,
});

function Overview() {
  const stats = useQuery(statsQuery);
  const appsEnabled = useQuery(configQuery).data?.appsEnabled ?? false;
  const s = stats.data?.stats;
  const tiles = s
    ? [
        { label: "Users", value: formatNumber(s.users), hint: `${s.platformAdmins} admin · ${s.bannedUsers} banned` },
        { label: "Organizations", value: formatNumber(s.orgs) },
        { label: "Active files", value: formatNumber(s.files) },
        { label: "Storage used", value: formatBytes(s.storageBytes) },
        { label: "Active sessions", value: formatNumber(s.activeSessions) },
        { label: "Active API keys", value: formatNumber(s.activeApiKeys) },
        { label: "Pending invitations", value: formatNumber(s.pendingInvitations) },
        ...(appsEnabled ? [{ label: "Apps", value: formatNumber(s.apps) }] : []),
      ]
    : [];

  return (
    <>
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Platform overview</h1>
        <p className="text-sm text-muted-foreground">Everything on this Hoard server.</p>
      </div>
      {stats.isPending ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4" aria-busy="true">
          {Array.from({ length: 7 }, (_, i) => (
            <Skeleton key={i} className="h-24" />
          ))}
        </div>
      ) : stats.isError ? (
        <p className="text-sm text-muted-foreground">{humanError(stats.error, "Stats could not be loaded.")}</p>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {tiles.map((t) => (
            <Card key={t.label}>
              <CardHeader>
                <CardDescription>{t.label}</CardDescription>
                <CardTitle className="text-2xl tabular-nums">{t.value}</CardTitle>
                {t.hint ? <p className="text-xs text-muted-foreground">{t.hint}</p> : null}
              </CardHeader>
            </Card>
          ))}
        </div>
      )}
    </>
  );
}
