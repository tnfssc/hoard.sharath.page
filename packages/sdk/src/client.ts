import type {
  AccessPolicy,
  AppConnectors,
  AppSession,
  Connection,
  ConnectionAuth,
  ConnectionTestResult,
  CreateConnectionBody,
  AdminOrg,
  AdminStats,
  AdminUser,
  ApiKey,
  App,
  DeployResult,
  Deployment,
  FileItem,
  Invitation,
  Me,
  Member,
  Membership,
  PublicConfig,
  PublicInvitation,
  QuotaLimits,
  QuotaOverrides,
  Role,
  TxResult,
  UploadProgress,
  Usage,
  UsageCounters,
  UsageDay,
} from "./types";
import { logsQueryString, type LogQuery, type LogsResponse } from "./logs";

export const DEFAULT_BASE_URL = "/_hoard/api/v1";
export const CSRF_HEADER = "X-Hoard-CSRF";

/** Error thrown for every non-2xx core API response. `message` is safe to show. */
export class HoardApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "HoardApiError";
    this.status = status;
    this.code = code;
  }
}

export interface ClientOptions {
  /** Core API root. Defaults to the same-origin `/_hoard/api/v1`. */
  baseUrl?: string;
  /** `hrd_…` key for CLIs/agents. Browsers use the session cookie instead. */
  apiKey?: string;
  fetch?: typeof fetch;
}

type UsageResponse = { since: string; days: UsageDay[]; total: UsageCounters };

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

/**
 * Plain-HTTP client for the hoard core API. Panels use exactly this — no
 * private endpoints — so they can run as ordinary hoard apps later.
 */
export function createHoardClient(options: ClientOptions = {}) {
  const baseUrl = (options.baseUrl ?? DEFAULT_BASE_URL).replace(/\/$/, "");
  const doFetch = options.fetch ?? ((...args: Parameters<typeof fetch>) => fetch(...args));

  async function request<T>(method: Method, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    // Blobs (bundles, files) go as raw bytes; everything else as JSON.
    const raw = body instanceof Blob;
    if (raw) headers["Content-Type"] = body.type || "application/octet-stream";
    else if (body !== undefined) headers["Content-Type"] = "application/json";
    if (options.apiKey) headers.Authorization = `Bearer ${options.apiKey}`;
    // Cookie-authenticated mutations must prove same-origin intent.
    else if (method !== "GET") headers[CSRF_HEADER] = "1";

    let res: Response;
    try {
      res = await doFetch(`${baseUrl}${path}`, {
        method,
        headers,
        body: raw ? body : body === undefined ? undefined : JSON.stringify(body),
        credentials: "same-origin",
      });
    } catch {
      throw new HoardApiError(0, "network", "Could not reach the server. Check your connection and retry.");
    }
    const text = await res.text();
    let data: unknown = undefined;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        data = undefined;
      }
    }
    if (!res.ok) {
      const err = (data as { error?: { code?: unknown; message?: unknown } } | undefined)?.error;
      throw new HoardApiError(
        res.status,
        typeof err?.code === "string" ? err.code : "http_" + res.status,
        typeof err?.message === "string" ? err.message : "Something went wrong. Try again.",
      );
    }
    return data as T;
  }

  const enc = encodeURIComponent;

  function sendBlobWithProgress<T>(
    method: Method,
    path: string,
    blob: Blob,
    contentType: string,
    signal?: AbortSignal,
    onProgress?: (loaded: number, total: number) => void,
  ): Promise<T> {
    if (typeof XMLHttpRequest === "undefined" || options.fetch) {
      return request<T>(method, path, blob);
    }
    return new Promise<T>((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open(method, `${baseUrl}${path}`, true);
      xhr.withCredentials = false;
      xhr.setRequestHeader("Accept", "application/json");
      xhr.setRequestHeader("Content-Type", contentType || "application/octet-stream");
      if (options.apiKey) xhr.setRequestHeader("Authorization", `Bearer ${options.apiKey}`);
      else if (method !== "GET") xhr.setRequestHeader(CSRF_HEADER, "1");

      const onAbort = () => {
        xhr.abort();
        reject(new HoardApiError(0, "aborted", "Upload canceled."));
      };
      if (signal?.aborted) {
        onAbort();
        return;
      }
      signal?.addEventListener("abort", onAbort, { once: true });

      xhr.upload.onprogress = (ev) => {
        if (onProgress) onProgress(ev.loaded, ev.lengthComputable ? ev.total : blob.size);
      };
      xhr.onerror = () => {
        signal?.removeEventListener("abort", onAbort);
        reject(new HoardApiError(0, "network", "Could not reach the server. Check your connection and retry."));
      };
      xhr.onload = () => {
        signal?.removeEventListener("abort", onAbort);
        let data: unknown = undefined;
        if (xhr.responseText) {
          try {
            data = JSON.parse(xhr.responseText);
          } catch {
            data = undefined;
          }
        }
        if (xhr.status < 200 || xhr.status >= 300) {
          const err = (data as { error?: { code?: unknown; message?: unknown } } | undefined)?.error;
          reject(
            new HoardApiError(
              xhr.status,
              typeof err?.code === "string" ? err.code : "http_" + xhr.status,
              typeof err?.message === "string" ? err.message : "Upload failed. Try again.",
            ),
          );
          return;
        }
        resolve(data as T);
      };
      xhr.send(blob);
    });
  }

  return {
    request,
    config: () => request<PublicConfig>("GET", "/config"),
    me: () => request<Me>("GET", "/me"),
    auth: {
      signUp: (body: { name: string; email: string; password: string; invitationId?: string }) =>
        request<Me>("POST", "/auth/sign-up", body),
      signIn: (body: { email: string; password: string }) => request<Me>("POST", "/auth/sign-in", body),
      signOut: () => request<{ ok: true }>("POST", "/auth/sign-out"),
      /** Always `{ok: true}` for a valid address; needs mail on the server (404 `mail_disabled` otherwise). */
      forgotPassword: (email: string) => request<{ ok: true }>("POST", "/auth/password/forgot", { email }),
      /** Sets the new password and signs the user out everywhere. Does not sign in. */
      resetPassword: (body: { token: string; password: string }) =>
        request<{ ok: true }>("POST", "/auth/password/reset", body),
    },
    setActiveOrg: (orgId: string) => request<Me>("PUT", "/me/active-org", { orgId }),
    orgs: {
      list: () => request<{ orgs: Membership[] }>("GET", "/orgs"),
      create: (body: { name: string; slug?: string }) => request<{ org: Membership } & TxResult>("POST", "/orgs", body),
    },
    org: {
      get: () => request<{ org: Membership }>("GET", "/org"),
      rename: (name: string) => request<TxResult>("PATCH", "/org", { name }),
      setDefaultFileTtl: (defaultFileTtl: string) =>
        request<{ defaultFileTtl: string } & TxResult>("PATCH", "/org/file-settings", { defaultFileTtl }),
      usage: () => request<{ limits: QuotaLimits; usage: Usage }>("GET", "/org/usage"),
      members: () => request<{ members: Member[] }>("GET", "/org/members"),
      setRole: (userId: string, role: Role) => request<TxResult>("PATCH", `/org/members/${enc(userId)}`, { role }),
      removeMember: (userId: string) => request<TxResult>("DELETE", `/org/members/${enc(userId)}`),
      invitations: () => request<{ invitations: Invitation[] }>("GET", "/org/invitations"),
      /** `emailed` is true when SMTP sent the link; the link is returned either way. */
      invite: (body: { email: string; role: Role }) =>
        request<{ invitation: Invitation; emailed: boolean } & TxResult>("POST", "/org/invitations", body),
      revokeInvitation: (id: string) => request<TxResult>("DELETE", `/org/invitations/${enc(id)}`),
      apiKeys: () => request<{ apiKeys: ApiKey[] }>("GET", "/org/api-keys"),
      createApiKey: (name: string) =>
        request<{ apiKey: ApiKey; key: string } & TxResult>("POST", "/org/api-keys", { name }),
      revokeApiKey: (id: string) => request<TxResult>("DELETE", `/org/api-keys/${enc(id)}`),
    },
    files: {
      list: () => request<{ files: FileItem[] }>("GET", "/files"),
      /**
       * Upload a file with progress reporting. Automatically switches to
       * chunked uploads (50 MiB default) for large files so videos > 100 MB
       * upload cleanly behind Cloudflare Tunnel.
       */
      upload: async (
        file: File,
        opts: {
          ttl?: string;
          filename?: string;
          chunkSizeBytes?: number;
          signal?: AbortSignal;
          onProgress?: (p: UploadProgress) => void;
        } = {},
      ): Promise<{ file: FileItem } & TxResult> => {
        const filename = opts.filename || file.name || "file";
        const chunkSize = opts.chunkSizeBytes ?? 50 * 1024 * 1024;
        const total = file.size;

        if (total <= chunkSize) {
          const q = new URLSearchParams();
          if (opts.ttl) q.set("ttl", opts.ttl);
          const qs = q.toString() ? `?${q.toString()}` : "";
          const res = await sendBlobWithProgress<{ file: FileItem } & TxResult>(
            "PUT",
            `/files/upload/${enc(filename)}${qs}`,
            file,
            file.type || "application/octet-stream",
            opts.signal,
            (loaded) => opts.onProgress?.({ loaded: Math.min(loaded, total), total }),
          );
          opts.onProgress?.({ loaded: total, total });
          return res;
        }

        const init = await request<{ uploadId: string; chunkSize: number; expiresAt: number }>(
          "POST",
          "/files/uploads",
          {
            filename,
            size: total,
            contentType: file.type || "",
            ttl: opts.ttl || "",
          },
        );
        const partSize = Math.min(chunkSize, init.chunkSize || chunkSize);
        const totalChunks = Math.ceil(total / partSize);
        let uploadedBase = 0;

        try {
          for (let i = 0; i < totalChunks; i++) {
            if (opts.signal?.aborted) {
              throw new HoardApiError(0, "aborted", "Upload canceled.");
            }
            const start = i * partSize;
            const end = Math.min(start + partSize, total);
            const slice = file.slice(start, end);

            let lastErr: unknown;
            for (let attempt = 0; attempt < 3; attempt++) {
              try {
                await sendBlobWithProgress<{ index: number; bytes: number }>(
                  "PUT",
                  `/files/uploads/${enc(init.uploadId)}/chunks/${i}`,
                  slice,
                  "application/octet-stream",
                  opts.signal,
                  (loaded) =>
                    opts.onProgress?.({
                      loaded: Math.min(uploadedBase + loaded, total),
                      total,
                      chunkIndex: i,
                      totalChunks,
                    }),
                );
                lastErr = undefined;
                break;
              } catch (err) {
                lastErr = err;
                if (opts.signal?.aborted || (err instanceof HoardApiError && err.status >= 400 && err.status < 500)) {
                  throw err;
                }
              }
            }
            if (lastErr) throw lastErr;
            uploadedBase = end;
            opts.onProgress?.({ loaded: uploadedBase, total, chunkIndex: i + 1, totalChunks });
          }

          return await request<{ file: FileItem } & TxResult>("POST", `/files/uploads/${enc(init.uploadId)}/complete`, {
            chunks: totalChunks,
          });
        } catch (err) {
          void request("DELETE", `/files/uploads/${enc(init.uploadId)}`).catch(() => {});
          throw err;
        }
      },
      update: (id: string, body: { filename?: string; ttl?: string }) =>
        request<{ file: FileItem } & TxResult>("PATCH", `/files/${enc(id)}`, body),
      delete: (id: string) => request<TxResult>("DELETE", `/files/${enc(id)}`),
    },
    apps: {
      list: () => request<{ apps: App[] }>("GET", "/apps"),
      /** Empty label = random. */
      create: (body: { label?: string; name?: string }) => request<{ app: App } & TxResult>("POST", "/apps", body),
      get: (id: string) => request<{ app: App }>("GET", `/apps/${enc(id)}`),
      rename: (id: string, name: string) => request<TxResult>("PATCH", `/apps/${enc(id)}`, { name }),
      delete: (id: string) => request<TxResult>("DELETE", `/apps/${enc(id)}`),
      deployments: (id: string) => request<{ deployments: Deployment[] }>("GET", `/apps/${enc(id)}/deployments`),
      /** A zip or tar.gz bundle; becomes the active deployment. */
      deploy: (id: string, bundle: Blob) => request<DeployResult>("POST", `/apps/${enc(id)}/deployments`, bundle),
      /** No deploymentId = the deployment before the active one. */
      rollback: (id: string, deploymentId?: string) =>
        request<DeployResult>("POST", `/apps/${enc(id)}/rollback`, deploymentId ? { deploymentId } : undefined),
      setAccess: (id: string, policy: AccessPolicy) =>
        request<{ accessPolicy: AccessPolicy } & TxResult>("PUT", `/apps/${enc(id)}/access`, policy),
      usage: (id: string, days = 30) => request<UsageResponse>("GET", `/apps/${enc(id)}/usage?days=${days}`),
      setLogsEnabled: (id: string, logsEnabled: boolean) =>
        request<TxResult>("PATCH", `/apps/${enc(id)}`, { logsEnabled }),
      logs: (id: string, query?: LogQuery) =>
        request<LogsResponse>("GET", `/apps/${enc(id)}/logs${logsQueryString(query)}`),
      clearLogs: (id: string) => request<{ deleted: number }>("DELETE", `/apps/${enc(id)}/logs`),
      /** URL for an EventSource live tail (cookie auth; see docs/core-api.md#function-logs). */
      logsStreamUrl: (id: string, query?: LogQuery) => `${baseUrl}/apps/${enc(id)}/logs${logsQueryString(query, true)}`,
    },
    access: {
      /** Your app sessions: browsers signed in to protected apps. */
      sessions: () => request<{ sessions: AppSession[] }>("GET", "/access/sessions"),
      revokeSession: (id: string) => request<{ ok: true }>("DELETE", `/access/sessions/${enc(id)}`),
      revokeAllSessions: () => request<{ ok: true }>("DELETE", "/access/sessions"),
      /** The org's default policy for new apps (`public` when unset). */
      orgPolicy: () => request<{ accessPolicy: AccessPolicy }>("GET", "/org/access-policy"),
      setOrgPolicy: (policy: AccessPolicy) =>
        request<{ accessPolicy: AccessPolicy } & TxResult>("PUT", "/org/access-policy", policy),
    },
    connectors: {
      connections: () => request<{ connections: Connection[] }>("GET", "/connectors/connections"),
      createConnection: (body: CreateConnectionBody) =>
        request<{ connection: Connection } & TxResult>("POST", "/connectors/connections", body),
      /** composio connections take only `secret`. */
      updateConnection: (id: string, body: { baseUrl?: string; auth?: ConnectionAuth; secret?: string }) =>
        request<{ connection: Connection } & TxResult>("PATCH", `/connectors/connections/${enc(id)}`, body),
      deleteConnection: (id: string) =>
        request<{ ok: true } & TxResult>("DELETE", `/connectors/connections/${enc(id)}`),
      test: (id: string, body?: { method?: "GET" | "HEAD" | "POST"; path?: string }) =>
        request<ConnectionTestResult>("POST", `/connectors/connections/${enc(id)}/test`, body),
      /** The app's active deployment's hoard.json bindings and whether each resolves. */
      appStatus: (appId: string) => request<AppConnectors>("GET", `/apps/${enc(appId)}/connectors`),
    },
    usage: {
      daily: (days = 30, appId?: string) =>
        request<UsageResponse>("GET", `/usage/daily?days=${days}${appId ? `&appId=${enc(appId)}` : ""}`),
    },
    invitations: {
      get: (id: string) => request<PublicInvitation>("GET", `/invitations/${enc(id)}`),
      accept: (id: string) => request<{ orgId: string } & TxResult>("POST", `/invitations/${enc(id)}/accept`),
    },
    admin: {
      stats: () => request<{ stats: AdminStats }>("GET", "/admin/stats"),
      users: () => request<{ users: AdminUser[] }>("GET", "/admin/users"),
      updateUser: (id: string, body: { banned?: boolean; banReason?: string; platformAdmin?: boolean }) =>
        request<{ ok: true } & TxResult>("PATCH", `/admin/users/${enc(id)}`, body),
      /**
       * A reset link for a user. deliver "email" mails it (no url back);
       * "link" returns `url` for the admin to hand over. Default: email when mail is on.
       */
      issuePasswordReset: (id: string, deliver?: "email" | "link") =>
        request<{ emailed: boolean; expiresAt: number; url?: string }>(
          "POST",
          `/admin/users/${enc(id)}/password-reset`,
          deliver ? { deliver } : undefined,
        ),
      orgs: () => request<{ orgs: AdminOrg[]; defaults: QuotaLimits }>("GET", "/admin/orgs"),
      setQuota: (orgId: string, overrides: QuotaOverrides) =>
        request<{ limits: QuotaLimits; overrides: QuotaOverrides } & TxResult>(
          "PUT",
          `/admin/orgs/${enc(orgId)}/quota`,
          overrides,
        ),
    },
  };
}

export type HoardClient = ReturnType<typeof createHoardClient>;
