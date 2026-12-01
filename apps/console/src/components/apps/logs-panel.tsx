import type { AppRow, LogEntry, LogLevel } from "@hoard/sdk";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@hoard/ui/components/ui/alert-dialog";
import { Badge } from "@hoard/ui/components/ui/badge";
import { Button } from "@hoard/ui/components/ui/button";
import { Card, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Label } from "@hoard/ui/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@hoard/ui/components/ui/select";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Switch } from "@hoard/ui/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation } from "@tanstack/react-query";
import { Pause, Play } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { hoard } from "@/lib/hoard";
import { toastOnFailure, useLive } from "@/lib/live";
import { BACKLOG, LEVEL_FILTERS, clockTime, mergeNewestFirst, outcomeLabel, requestSummary } from "@/lib/logs";

type TailStatus = "connecting" | "live" | "reconnecting" | "ended";

/**
 * Live tail over GET /apps/{id}/logs?follow=1 (SSE). The stream starts with
 * a backlog, then sends lines as the runtime reports them. While paused the
 * stream stays open and new lines wait in `held`, so resuming loses nothing.
 * Entries arrive in bursts; they are applied once per animation frame. The
 * caller remounts (key) to change app or level, which resets everything.
 */
function useLogTail(appId: string, level: LogLevel) {
  const [entries, setEntries] = useState<LogEntry[]>([]);
  const [status, setStatus] = useState<TailStatus>("connecting");
  const [paused, setPaused] = useState(false);
  const [held, setHeld] = useState(0);
  const [liveFrom, setLiveFrom] = useState(Number.MAX_SAFE_INTEGER);
  const pausedRef = useRef(false);
  const heldRef = useRef<LogEntry[]>([]);

  function togglePause() {
    const next = !pausedRef.current;
    pausedRef.current = next;
    setPaused(next);
    if (!next && heldRef.current.length) {
      const queued = heldRef.current;
      heldRef.current = [];
      setHeld(0);
      setEntries((list) => mergeNewestFirst(list, queued));
    }
  }

  useEffect(() => {
    let queue: LogEntry[] = [];
    let frame = 0;
    let ready = false;
    let newest = 0;
    const flush = () => {
      frame = 0;
      const batch = queue;
      queue = [];
      for (const e of batch) newest = Math.max(newest, e.id);
      if (pausedRef.current && ready) {
        heldRef.current.push(...batch);
        setHeld(heldRef.current.length);
      } else {
        setEntries((list) => mergeNewestFirst(list, batch));
      }
    };
    const src = new EventSource(hoard.apps.logsStreamUrl(appId, { limit: BACKLOG, level }));
    src.addEventListener("entry", (ev) => {
      queue.push(JSON.parse((ev as MessageEvent<string>).data) as LogEntry);
      if (!frame) frame = requestAnimationFrame(flush);
    });
    src.addEventListener("ready", () => {
      if (frame) {
        cancelAnimationFrame(frame);
        flush();
      }
      // Only lines after the backlog animate in.
      setLiveFrom(newest);
      ready = true;
      setStatus("live");
    });
    src.addEventListener("dropped", (ev) => {
      const { count } = JSON.parse((ev as MessageEvent<string>).data) as { count: number };
      toast.warning(`${count} log lines arrived faster than this tab could show them and were skipped.`);
    });
    src.addEventListener("end", () => {
      src.close();
      setStatus("ended");
    });
    src.onerror = () => {
      // EventSource reconnects by itself and resumes after the last id.
      setStatus((s) => (s === "ended" ? s : "reconnecting"));
    };
    return () => {
      if (frame) cancelAnimationFrame(frame);
      src.close();
    };
  }, [appId, level]);

  return { entries, setEntries, status, paused, togglePause, held, liveFrom };
}

const LEVEL_BADGE: Record<LogLevel, "destructive" | "outline" | "secondary" | "ghost"> = {
  error: "destructive",
  warn: "outline",
  info: "secondary",
  debug: "ghost",
};

const STATUS_TEXT: Record<TailStatus, string> = {
  connecting: "Connecting…",
  live: "Live",
  reconnecting: "Reconnecting…",
  ended: "Stopped (signed out or switched organization). Reload to resume.",
};

export function LogsPanel({ app }: { app: AppRow }) {
  const { apps } = useLive();
  const [level, setLevel] = useState<LogLevel>("debug");

  function setEnabled(on: boolean) {
    toastOnFailure(
      apps.update(app.id, (d) => {
        d.logsEnabled = on;
      }),
      on ? "Could not turn logs on." : "Could not turn logs off.",
    );
  }

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-4">
          <div className="space-y-1.5">
            <CardTitle>Function logs</CardTitle>
            <CardDescription className="max-w-prose">
              Console output from this app's functions and one line per request (method, path, status, time, outcome).
              Query strings, headers and bodies are never stored. Kept for 3 days, newest 10,000 lines.
            </CardDescription>
          </div>
          <div className="flex items-center gap-2">
            <Switch id="logs-enabled" checked={app.logsEnabled} onCheckedChange={setEnabled} />
            <Label htmlFor="logs-enabled">Record logs</Label>
          </div>
        </CardHeader>
      </Card>
      <LiveTail key={`${app.id}:${level}`} app={app} level={level} onLevel={setLevel} />
    </div>
  );
}

function LiveTail({ app, level, onLevel }: { app: AppRow; level: LogLevel; onLevel: (l: LogLevel) => void }) {
  const { entries, setEntries, status, paused, togglePause, held, liveFrom } = useLogTail(app.id, level);
  const clear = useMutation({
    mutationFn: () => hoard.apps.clearLogs(app.id),
    onSuccess: () => setEntries([]),
    onError: (err) => toast.error(humanError(err, "Could not delete the logs.")),
  });

  return (
    <section className="space-y-3" aria-labelledby="tail-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <h2 id="tail-heading" className="text-lg font-semibold tracking-tight">
            Live tail
          </h2>
          <span className="text-xs text-muted-foreground" role="status" aria-live="polite">
            {paused ? `Paused${held ? ` · ${held} new` : ""}` : STATUS_TEXT[status]}
          </span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Select value={level} onValueChange={(v) => onLevel(v as LogLevel)}>
            <SelectTrigger size="sm" className="w-48" aria-label="Minimum level">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {LEVEL_FILTERS.map((f) => (
                <SelectItem key={f.value} value={f.value}>
                  {f.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button variant="outline" size="sm" onClick={togglePause} aria-pressed={paused}>
            {paused ? <Play aria-hidden /> : <Pause aria-hidden />}
            {paused ? "Resume" : "Pause"}
          </Button>
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button variant="ghost" size="sm" disabled={clear.isPending}>
                Delete logs
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Delete this app's logs?</AlertDialogTitle>
                <AlertDialogDescription>
                  Every stored line goes now. Recording continues if logs are on.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction variant="destructive" onClick={() => clear.mutate()}>
                  Delete logs
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </div>
      </div>

      {status === "connecting" ? (
        <div className="space-y-2" aria-busy="true" aria-label="Loading logs">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-9 w-full" />
          ))}
        </div>
      ) : entries.length === 0 ? (
        <LogsEmpty app={app} />
      ) : (
        <div className="max-h-[70vh] overflow-auto rounded-lg border">
          <Table>
            <TableHeader className="sticky top-0 bg-background">
              <TableRow>
                <TableHead className="w-28">Time</TableHead>
                <TableHead className="w-20">Level</TableHead>
                <TableHead className="w-64">Request</TableHead>
                <TableHead>Message</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((e) => (
                <LogRow key={e.id} entry={e} animate={e.id > liveFrom} />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </section>
  );
}

function LogRow({ entry: e, animate }: { entry: LogEntry; animate: boolean }) {
  const isRequest = e.kind === "request";
  const failed = isRequest && e.outcome !== "ok" && e.outcome !== "canceled";
  return (
    <TableRow
      data-state={isRequest ? "selected" : undefined}
      style={animate ? { animation: "content-enter var(--dur-fast) var(--ease)" } : undefined}
    >
      <TableCell className="align-top font-mono text-xs text-muted-foreground tabular-nums">
        <time dateTime={new Date(e.ts).toISOString()} title={new Date(e.ts).toLocaleString()}>
          {clockTime(e.ts)}
        </time>
      </TableCell>
      <TableCell className="align-top">
        <Badge variant={LEVEL_BADGE[e.level]}>{e.level}</Badge>
      </TableCell>
      <TableCell className="align-top">
        {isRequest ? (
          <div className="space-y-1">
            <Badge variant={failed ? "destructive" : "outline"}>{outcomeLabel(e.outcome)}</Badge>
            <div className="font-mono text-xs break-all">{requestSummary(e)}</div>
          </div>
        ) : e.requestId ? (
          <span className="font-mono text-xs text-muted-foreground" title={`Request ${e.requestId}`}>
            {e.requestId.slice(0, 8)}
          </span>
        ) : (
          <span className="text-xs text-muted-foreground">outside a request</span>
        )}
      </TableCell>
      <TableCell className="align-top font-mono text-xs break-words whitespace-pre-wrap">
        {e.message ?? ""}
        {isRequest && e.requestId ? <span className="block text-muted-foreground">request {e.requestId}</span> : null}
      </TableCell>
    </TableRow>
  );
}

function LogsEmpty({ app }: { app: AppRow }) {
  if (!app.logsEnabled) {
    return (
      <Empty className="min-h-64 border border-dashed">
        <EmptyHeader>
          <EmptyTitle>Logs are off</EmptyTitle>
          <EmptyDescription>
            Turn on <strong>Record logs</strong> above to keep console output and a line per request from this app's
            functions. Nothing is recorded until then. From a terminal: <code>hoard logs {app.label} --follow</code>.
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }
  return (
    <Empty className="min-h-64 border border-dashed">
      <EmptyHeader>
        <EmptyTitle>Waiting for requests</EmptyTitle>
        <EmptyDescription>
          Call one of the app's functions (<code>/api/…</code>); its lines show here within a second. Static files are
          not logged.
        </EmptyDescription>
      </EmptyHeader>
    </Empty>
  );
}
