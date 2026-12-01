import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@hoard/ui/components/ui/tooltip";
import { formatBytes, formatNumber } from "@hoard/ui/lib/format";

import type { DayTotals } from "@/lib/apps";

const dayFmt = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
const shortDay = (day: string) => dayFmt.format(new Date(`${day}T00:00:00Z`));
const ms = (n: number) => `${formatNumber(n)} ms`;

interface Metric {
  title: string;
  value: (d: DayTotals) => number;
  format: (n: number) => string;
  detail?: (d: DayTotals) => string;
}

const METRICS: Metric[] = [
  {
    title: "Requests",
    value: (d) => d.requests,
    format: formatNumber,
    detail: (d) => `${formatNumber(d.functionRequests)} function · ${formatNumber(d.staticRequests)} static`,
  },
  { title: "CPU time", value: (d) => d.cpuMs, format: ms },
  { title: "Egress", value: (d) => d.egressBytes, format: formatBytes },
];

/**
 * Daily usage as small multiples: one single-series column chart per
 * measure (they have different units, so never a shared or dual axis). Each
 * column is focusable with a tooltip; the table below carries every value.
 */
export function UsageCharts({ days, label }: { days: DayTotals[]; label: string }) {
  return (
    <TooltipProvider delayDuration={0}>
      <div className="grid gap-4 md:grid-cols-3">
        {METRICS.map((m) => (
          <ColumnChart key={m.title} metric={m} days={days} label={label} />
        ))}
      </div>
      <details className="group text-sm">
        <summary className="cursor-pointer text-muted-foreground select-none hover:text-foreground">
          Show as table
        </summary>
        <div className="mt-3 rounded-lg border">
          <Table>
            <caption className="sr-only">{label}, per UTC day</caption>
            <TableHeader>
              <TableRow>
                <TableHead>Day (UTC)</TableHead>
                <TableHead className="text-right">Function requests</TableHead>
                <TableHead className="text-right">Static requests</TableHead>
                <TableHead className="text-right">CPU time</TableHead>
                <TableHead className="text-right">Egress</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {[...days].reverse().map((d) => (
                <TableRow key={d.day}>
                  <TableCell>{shortDay(d.day)}</TableCell>
                  <TableCell className="text-right tabular-nums">{formatNumber(d.functionRequests)}</TableCell>
                  <TableCell className="text-right tabular-nums">{formatNumber(d.staticRequests)}</TableCell>
                  <TableCell className="text-right tabular-nums">{ms(d.cpuMs)}</TableCell>
                  <TableCell className="text-right tabular-nums">{formatBytes(d.egressBytes)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      </details>
    </TooltipProvider>
  );
}

function ColumnChart({ metric, days, label }: { metric: Metric; days: DayTotals[]; label: string }) {
  const values = days.map(metric.value);
  const max = Math.max(...values, 0);
  const total = values.reduce((a, b) => a + b, 0);
  const first = days[0];
  const last = days[days.length - 1];

  return (
    <figure className="flex flex-col gap-3 rounded-lg border p-4">
      <figcaption className="space-y-0.5">
        <div className="text-sm text-muted-foreground">{metric.title}</div>
        <div className="text-2xl font-semibold tracking-tight tabular-nums">{metric.format(total)}</div>
        <div className="text-xs text-muted-foreground">
          {label}, last {days.length} days
        </div>
      </figcaption>
      <div className="relative">
        {/* Recessive scale: the peak on top, the baseline below. */}
        <div className="mb-1 h-4 text-right text-[11px] text-muted-foreground tabular-nums" aria-hidden>
          {max > 0 ? metric.format(max) : ""}
        </div>
        <div
          className="flex h-28 items-end gap-0.5 border-b border-border"
          role="group"
          aria-label={`${metric.title} per day`}
        >
          {days.map((d, i) => {
            const v = values[i] ?? 0;
            const pct = max > 0 ? (v / max) * 100 : 0;
            const text = `${shortDay(d.day)}: ${metric.format(v)}`;
            return (
              <Tooltip key={d.day}>
                <TooltipTrigger asChild>
                  {/* The whole column slot is the hit target, not just the painted bar. */}
                  <div
                    tabIndex={0}
                    aria-label={metric.detail ? `${text} (${metric.detail(d)})` : text}
                    className="group/col flex h-full min-w-0 flex-1 items-end justify-center rounded-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
                  >
                    <div
                      className="w-full max-w-6 rounded-t-[4px] bg-primary/80 group-hover/col:bg-primary group-focus-visible/col:bg-primary"
                      style={{
                        height: v > 0 ? `max(${pct}%, 2px)` : 0,
                        transition:
                          "height var(--dur-base) var(--ease), background-color var(--dur-instant) var(--ease)",
                      }}
                    />
                  </div>
                </TooltipTrigger>
                <TooltipContent>
                  <div className="font-semibold tabular-nums">{metric.format(v)}</div>
                  <div>{shortDay(d.day)} (UTC)</div>
                  {metric.detail ? <div>{metric.detail(d)}</div> : null}
                </TooltipContent>
              </Tooltip>
            );
          })}
        </div>
        <div className="mt-1 flex justify-between text-[11px] text-muted-foreground" aria-hidden>
          <span>{first ? shortDay(first.day) : ""}</span>
          <span>{last ? "Today" : ""}</span>
        </div>
      </div>
    </figure>
  );
}
