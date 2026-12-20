import type {
  AdminOrg,
  AdminStats,
  AdminUser,
  ApiKey,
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
  UploadProgress,
  Usage,
} from "./types";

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
  baseUrl?: string;
  apiKey?: string;
  fetch?: typeof fetch;
}

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

function parseResponse<T>(status: number, text: string, fallbackMsg: string): T {
  let data: unknown = undefined;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = undefined;
    }
  }
  if (status < 200 || status >= 300) {
    const err = (data as { error?: { code?: unknown; message?: unknown } } | undefined)?.error;
    throw new HoardApiError(
      status,
      typeof err?.code === "string" ? err.code : "http_" + status,
      typeof err?.message === "string" ? err.message : fallbackMsg,
    );
  }
  return data as T;
}

export function createHoardClient(options: ClientOptions = {}) {
  const baseUrl = (options.baseUrl ?? DEFAULT_BASE_URL).replace(/\/$/, "");
  const doFetch = options.fetch ?? ((...args: Parameters<typeof fetch>) => fetch(...args));
  const enc = encodeURIComponent;

  function authHeaders(method: Method, contentType?: string): Record<string, string> {
    const h: Record<string, string> = { Accept: "application/json" };
    if (contentType) h["Content-Type"] = contentType;
    if (options.apiKey) h.Authorization = `Bearer ${options.apiKey}`;
    else if (method !== "GET") h[CSRF_HEADER] = "1";
    return h;
  }

  async function request<T>(method: Method, path: string, body?: unknown): Promise<T> {
    const raw = body instanceof Blob;
    const ct = raw ? body.type || "application/octet-stream" : body !== undefined ? "application/json" : undefined;
    let res: Response;
    try {
      res = await doFetch(`${baseUrl}${path}`, {
        method,
        headers: authHeaders(method, ct),
        body: raw ? body : body === undefined ? undefined : JSON.stringify(body),
        credentials: "same-origin",
      });
    } catch {
      throw new HoardApiError(0, "network", "Could not reach the server. Check your connection and retry.");
    }
    return parseResponse<T>(res.status, await res.text(), "Something went wrong. Try again.");
  }

  function sendBlobWithProgress<T>(
    method: Method,
    path: string,
    blob: Blob,
    contentType: string,
    signal?: AbortSignal,
    onProgress?: (loaded: number, total: number) => void,
  ): Promise<T> {
    if (typeof XMLHttpRequest === "undefined" || options.fetch) return request<T>(method, path, blob);
    return new Promise<T>((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open(method, `${baseUrl}${path}`, true);
      xhr.withCredentials = false;
      for (const [k, v] of Object.entries(authHeaders(method, contentType || "application/octet-stream"))) {
        xhr.setRequestHeader(k, v);
      }
      const onAbort = () => {
        xhr.abort();
        reject(new HoardApiError(0, "aborted", "Upload canceled."));
      };
      if (signal?.aborted) return onAbort();
      signal?.addEventListener("abort", onAbort, { once: true });
      xhr.upload.onprogress = (ev) => onProgress?.(ev.loaded, ev.lengthComputable ? ev.total : blob.size);
      xhr.onerror = () => {
        signal?.removeEventListener("abort", onAbort);
        reject(new HoardApiError(0, "network", "Could not reach the server. Check your connection and retry."));
      };
      xhr.onload = () => {
        signal?.removeEventListener("abort", onAbort);
        try {
          resolve(parseResponse<T>(xhr.status, xhr.responseText, "Upload failed. Try again."));
        } catch (err) {
          reject(err);
        }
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
      resetPassword: (body: { token: string; password: string }) =>
        request<{ ok: true }>("POST", "/auth/password/reset", body),
    },
    setActiveOrg: (orgId: string) => request<Me>("PUT", "/me/active-org", { orgId }),
    orgs: {
      list: () => request<{ orgs: Membership[] }>("GET", "/orgs"),
      create: (body: { name: string; slug?: string }) => request<{ org: Membership }>("POST", "/orgs", body),
    },
    org: {
      rename: (name: string) => request<{ ok: true }>("PATCH", "/org", { name }),
      setDefaultFileTtl: (defaultFileTtl: string) =>
        request<{ defaultFileTtl: string }>("PATCH", "/org/file-settings", { defaultFileTtl }),
      usage: () => request<{ limits: QuotaLimits; usage: Usage }>("GET", "/org/usage"),
      members: () => request<{ members: Member[] }>("GET", "/org/members"),
      setRole: (userId: string, role: Role) => request<{ ok: true }>("PATCH", `/org/members/${enc(userId)}`, { role }),
      removeMember: (userId: string) => request<{ ok: true }>("DELETE", `/org/members/${enc(userId)}`),
      invitations: () => request<{ invitations: Invitation[] }>("GET", "/org/invitations"),
      invite: (body: { email: string; role: Role }) =>
        request<{ invitation: Invitation }>("POST", "/org/invitations", body),
      revokeInvitation: (id: string) => request<{ ok: true }>("DELETE", `/org/invitations/${enc(id)}`),
      apiKeys: () => request<{ apiKeys: ApiKey[] }>("GET", "/org/api-keys"),
      createApiKey: (name: string) => request<{ apiKey: ApiKey; key: string }>("POST", "/org/api-keys", { name }),
      revokeApiKey: (id: string) => request<{ ok: true }>("DELETE", `/org/api-keys/${enc(id)}`),
    },
    files: {
      list: () => request<{ files: FileItem[] }>("GET", "/files"),
      upload: async (
        file: File,
        opts: {
          ttl?: string;
          filename?: string;
          chunkSizeBytes?: number;
          signal?: AbortSignal;
          onProgress?: (p: UploadProgress) => void;
        } = {},
      ): Promise<{ file: FileItem }> => {
        const filename = opts.filename || file.name || "file";
        const chunkSize = opts.chunkSizeBytes ?? 50 * 1024 * 1024;
        const total = file.size;

        if (total <= chunkSize) {
          const qs = opts.ttl ? `?ttl=${enc(opts.ttl)}` : "";
          const res = await sendBlobWithProgress<{ file: FileItem }>(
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
          { filename, size: total, contentType: file.type || "", ttl: opts.ttl || "" },
        );
        const partSize = Math.min(chunkSize, init.chunkSize || chunkSize);
        const totalChunks = Math.ceil(total / partSize);
        let uploadedBase = 0;

        try {
          for (let i = 0; i < totalChunks; i++) {
            if (opts.signal?.aborted) throw new HoardApiError(0, "aborted", "Upload canceled.");
            const end = Math.min((i + 1) * partSize, total);
            const slice = file.slice(i * partSize, end);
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
          return await request<{ file: FileItem }>("POST", `/files/uploads/${enc(init.uploadId)}/complete`, {
            chunks: totalChunks,
          });
        } catch (err) {
          void request("DELETE", `/files/uploads/${enc(init.uploadId)}`).catch(() => {});
          throw err;
        }
      },
      updateExpiry: (id: string, ttl: string) => request<{ file: FileItem }>("PATCH", `/files/${enc(id)}`, { ttl }),
      delete: (id: string) => request<{ ok: true }>("DELETE", `/files/${enc(id)}`),
    },
    invitations: {
      get: (id: string) => request<PublicInvitation>("GET", `/invitations/${enc(id)}`),
      accept: (id: string) => request<{ orgId: string }>("POST", `/invitations/${enc(id)}/accept`),
    },
    admin: {
      stats: () => request<{ stats: AdminStats }>("GET", "/admin/stats"),
      users: () => request<{ users: AdminUser[] }>("GET", "/admin/users"),
      updateUser: (id: string, body: { banned?: boolean; banReason?: string; platformAdmin?: boolean }) =>
        request<{ ok: true }>("PATCH", `/admin/users/${enc(id)}`, body),
      issuePasswordReset: (id: string) =>
        request<{ url: string; expiresAt: number }>("POST", `/admin/users/${enc(id)}/password-reset`),
      orgs: () => request<{ orgs: AdminOrg[]; defaults: QuotaLimits }>("GET", "/admin/orgs"),
      setQuota: (orgId: string, overrides: QuotaOverrides) =>
        request<{ limits: QuotaLimits; overrides: QuotaOverrides }>(
          "PUT",
          `/admin/orgs/${enc(orgId)}/quota`,
          overrides,
        ),
    },
  };
}
