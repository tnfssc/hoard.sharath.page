// hoard event worker: receives lifecycle events and console output of every
// user worker and posts them to Go (through the egress proxy's internal host).
// CPU time in events is cumulative per worker, so only the growth since the
// last event of the same worker is reported. Console lines (Log events) feed
// function logs; Go drops them for apps with logs off.

import { dataDirs, scrub, vfsDeployDir } from "../scrub.js";

const SECRET = Deno.env.get("HOARD_EDGE_SECRET") ?? "";
const ENDPOINT = "http://hoard.internal/events";
const MAX_MESSAGE = 4096;

type Report = {
  app: string;
  org: string;
  deploy: string;
  cpuMs: number;
  type: string;
  detail?: string;
  level?: string;
  requestId?: string;
  message?: string;
  ts?: number;
};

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
// Short enough that a live tail shows a line well within a second.
setInterval(flush, 250);

const LEVELS: Record<string, string> = { Debug: "debug", Info: "info", Warning: "warn", Error: "error" };
// prelude.js tags lines printed during a request with "\x1ehoard:<id>\x1e".
const TAG = /\x1ehoard:([0-9a-f]{1,32})\x1e/;
// deno-lint-ignore no-control-regex
const ANSI = /\x1b\[[0-9;]*m/g;
// Frames inside hoard's shim and the runtime say nothing about the app.
const SHIM_FRAMES = /\n\s+at [^\n]*(?:\/entries\/[^/\s]+\/[a-z]+\.js|ext:)[^\n]*/g;
const DATA_DIRS = dataDirs();
// Stack frames name the worker's VFS paths: the deployment's own files become
// deployment-relative, every other path is hidden (the same scrubber as the
// main service's errors).
const clean = (s: string, app: string, deploy: string) =>
  scrub(s.replace(ANSI, "").replace(SHIM_FRAMES, ""), deploy ? [vfsDeployDir(app, deploy)] : [], DATA_DIRS);

function logLine(msg: string, app: string, deploy: string): { requestId: string; message: string } {
  let requestId = "";
  const m = TAG.exec(msg);
  if (m) {
    requestId = m[1];
    msg = msg.slice(0, m.index) + msg.slice(m.index + m[0].length);
  }
  msg = clean(msg, app, deploy).replace(/\n$/, "");
  if (msg.length > MAX_MESSAGE) msg = msg.slice(0, MAX_MESSAGE);
  return { requestId, message: msg };
}

// deno-lint-ignore no-explicit-any
const em = new (globalThis as any).EventManager();
for await (const data of em) {
  if (!data) continue;
  const type: string = data.event_type;
  if (type === "Boot") continue;
  const ev = data.event ?? {};
  const meta = data.metadata ?? {};
  const attrs = meta.otel_attributes ?? {};
  const app = attrs["hoard.app"] ?? "";
  if (!app) continue;
  const org = attrs["hoard.org"] ?? "";
  const deploy = attrs["hoard.deploy"] ?? "";
  const ts = Date.parse(data.timestamp ?? "") || Date.now();
  if (type === "Log") {
    const { requestId, message } = logLine(String(ev.msg ?? ""), app, deploy);
    batch.push({ app, org, deploy, cpuMs: 0, type, level: LEVELS[ev.level] ?? "info", requestId, message, ts });
  } else {
    const exec: string = meta.execution_id ?? "";
    let cpuMs = 0;
    if (typeof ev.cpu_time_used === "number") {
      const prev = seen.get(exec) ?? 0;
      cpuMs = Math.max(0, ev.cpu_time_used - prev);
      seen.set(exec, Math.max(prev, ev.cpu_time_used));
    }
    if (type === "Shutdown") seen.delete(exec);
    if (seen.size > 10000) seen.clear();
    const detail = String(ev.reason ?? ev.exception ?? ev.msg ?? "").slice(0, MAX_MESSAGE * 2);
    const cleaned = clean(detail, app, deploy).slice(0, MAX_MESSAGE);
    batch.push({ app, org, deploy, cpuMs, type, detail: cleaned, ts });
  }
  if (batch.length >= 200) await flush();
}
