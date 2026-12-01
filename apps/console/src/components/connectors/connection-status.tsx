import type { ConnectionStatus } from "@hoard/sdk";
import { Badge } from "@hoard/ui/components/ui/badge";
import { CircleAlert, CircleCheck, CircleDashed } from "lucide-react";

import { STATUS_LABEL } from "@/lib/connectors";

const ICON = { ready: CircleCheck, pending: CircleDashed, error: CircleAlert } as const;

/** Connection status: icon + words, never color alone. */
export function ConnectionStatusBadge({ status, title }: { status: ConnectionStatus; title?: string }) {
  const Icon = ICON[status] ?? CircleAlert;
  return (
    <Badge variant={status === "error" ? "destructive" : status === "ready" ? "secondary" : "outline"} title={title}>
      <Icon aria-hidden />
      {STATUS_LABEL[status] ?? status}
    </Badge>
  );
}
