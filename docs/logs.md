# Function logs

Hoard can keep what an app's functions print (`console.log` and friends) plus one line per invocation
(method, path, status, wall time, outcome). It is **off by default, per app**: nothing is stored until someone
in the org turns it on.

## Turn it on

- Console: app → **Logs** tab → **Record logs**.
- CLI: `hoard logs <app> --enable` (`--disable` to stop).
- API: `PATCH /apps/{id}` with `{"logsEnabled": true}`.

Turning logs off stops recording; stored lines stay until they age out or someone deletes them
(**Delete logs** in the console, `DELETE /apps/{id}/logs`).

## Read them

```bash
hoard logs my-app                        # newest 100 lines
hoard logs my-app --since 10m --level error
hoard logs my-app --request 6aa480b652b8f5db
hoard logs my-app --follow               # live tail; Ctrl-C to stop
hoard logs my-app --json                 # {ok, app, logsEnabled, entries, hasMore}
hoard logs my-app --follow --json        # NDJSON: one entry per line, plus {"event": ...} notices
```

The console's Logs tab shows the same live tail with a level filter and pause. API details:
[core-api.md#function-logs](core-api.md#function-logs).

## What gets recorded

| Kind      | Fields                                                                                  |
| --------- | --------------------------------------------------------------------------------------- |
| `log`     | `level` (`debug`, `info`, `warn`, `error`), `message`, `requestId` (inside a request)   |
| `request` | `method`, `path` (no query string), `status`, `wallMs`, `outcome`, `message` on failure |

Outcomes: `ok`; `exception` (uncaught throw, also while the module loads; non-`Response` return; no default
export); `limit_exceeded` (CPU or memory limit); `timeout` (wall-clock limit); `boot_error` (the module didn't
parse or import); `quota_exceeded` (the org's daily request quota); `canceled` (the visitor went away); `error`
(the runtime failed).

Never recorded: request or response bodies, headers, cookies, query strings. Static files are not logged.
Anything your code prints is recorded as is, so don't print secrets.

Every logged invocation gets a request id. Your function sees it in the `Hoard-Request-Id` request header and
the visitor gets it back in the `Hoard-Request-Id` response header, so a failing request in the browser can be
looked up with `hoard logs <app> --request <id>`.

## Limits

| Limit                 | Value                                                                |
| --------------------- | -------------------------------------------------------------------- |
| Message size          | 4 KB (longer text is cut and marked `… [truncated]`)                 |
| Lines per request     | 100, then one "N more log lines … dropped" notice                    |
| Lines outside request | 100 per minute per app (module top level, timers after the response) |
| Kept per app          | newest 10,000 entries, none older than 3 days                        |
| Live tail delay       | under a second                                                       |

Logs don't count against the org's storage quota; the caps above bound them.

## Good to know

- Lines printed after the response is sent (`ctx.waitUntil`, streamed bodies) are kept without a request id.
- CPU time is not on request records: hoard learns CPU usage when an isolate ends, not per request (see usage).
- Stack traces show your app's paths (`api/x.js:3:9`), never server paths.

## Logs (for agents)

Debugging a function: ask the user before turning logs on for their app (`hoard logs <app> --enable`), reproduce
the request, then `hoard logs <app> --since 5m --level warn --json`. Failed invocations are entries with
`"kind": "request"` and an `outcome` other than `ok`, with the reason in `message`; their console lines share the
same `requestId`. `hoard logs <app> --follow --json` streams NDJSON while you call the function.
