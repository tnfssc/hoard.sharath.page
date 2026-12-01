// hoard event worker: receives lifecycle events of every user worker and
// posts CPU usage to Go (through the egress proxy's internal host). CPU time
// in events is cumulative per worker, so only the growth since the last event
// of the same worker is reported.

const SECRET = Deno.env.get("HOARD_EDGE_SECRET") ?? "";
const ENDPOINT = "http://hoard.internal/events";

type Report = { app: string; org: string; deploy: string; cpuMs: number; type: string; detail?: string };

let batch: Report[] = [];
const seen = new Map<string, number>();

async function flush() {
  if (batch.length === 0) return;
  const body = JSON.stringify(batch);
  batch = [];
  try {
    await fetch(ENDPOINT, {
      method: "POST",
      headers: { "content-type": "application/json", "x-hoard-secret": SECRET },
      body,
    });
  } catch (e) {
    console.error("hoard events: post failed", String(e));
  }
}
setInterval(flush, 1000);

// deno-lint-ignore no-explicit-any
const em = new (globalThis as any).EventManager();
for await (const data of em) {
  if (!data) continue;
  const type: string = data.event_type;
  if (type === "Log" || type === "Boot") continue;
  const ev = data.event ?? {};
  const meta = data.metadata ?? {};
  const attrs = meta.otel_attributes ?? {};
  const app = attrs["hoard.app"] ?? "";
  if (!app) continue;
  const exec: string = meta.execution_id ?? "";
  let cpuMs = 0;
  if (typeof ev.cpu_time_used === "number") {
    const prev = seen.get(exec) ?? 0;
    cpuMs = Math.max(0, ev.cpu_time_used - prev);
    seen.set(exec, Math.max(prev, ev.cpu_time_used));
  }
  if (type === "Shutdown") seen.delete(exec);
  if (seen.size > 10000) seen.clear();
  const detail = String(ev.reason ?? ev.exception ?? ev.msg ?? "").slice(0, 300);
  batch.push({ app, org: attrs["hoard.org"] ?? "", deploy: attrs["hoard.deploy"] ?? "", cpuMs, type, detail });
  if (batch.length >= 200) await flush();
}
