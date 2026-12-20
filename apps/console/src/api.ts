const API_PREFIX = "/_hoard/api/v1";
const CSRF_HEADER = "X-Hoard-CSRF";
const DEFAULT_CHUNK_BYTES = 50 * 1024 * 1024;
const CHUNK_RETRIES = 3;

export interface ServerConfig {
  signupMode: "open" | "closed";
  needsBootstrap: boolean;
  googleEnabled: boolean;
  defaultFileTtl: string;
  maxFileTtl: string;
  allowNeverExpire: boolean;
  maxFileUploadBytes: number;
  maxChunkBytes: number;
  chunkSizeBytes: number;
  maxStorageBytes: number;
}

export interface User {
  id: string;
  email: string;
  name: string;
  defaultFileTtl: string;
}

export interface Me {
  user: User | null;
  via?: "session" | "api_key";
  storageBytes?: number;
  limitBytes?: number;
}

export interface ApiKey {
  id: string;
  name: string;
  prefix: string;
  createdAt: number;
  lastUsedAt: number | null;
}

export interface FileItem {
  id: string;
  filename: string;
  contentType: string;
  size: number;
  sha256: string;
  expiresAt: number | null;
  createdAt: number;
  url: string;
  thumbUrl?: string;
}

export interface FilesResponse {
  files: FileItem[];
  storageBytes: number;
  limitBytes: number;
}

export interface UploadProgress {
  loaded: number;
  total: number;
  chunkIndex?: number;
  totalChunks?: number;
}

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

export function humanError(err: unknown, fallback = "Something went wrong. Try again."): string {
  if (err instanceof HoardApiError) return err.message || fallback;
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}

export function extractErrorMessage(body: string): { code: string; message: string } | null {
  try {
    const parsed = JSON.parse(body) as { error?: { code?: unknown; message?: unknown } };
    if (typeof parsed.error?.message === "string") {
      return {
        code: typeof parsed.error.code === "string" ? parsed.error.code : "unknown",
        message: parsed.error.message,
      };
    }
  } catch {
    // Non-JSON body (e.g. proxy 502)
  }
  return null;
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  if (method !== "GET" && method !== "HEAD") headers[CSRF_HEADER] = "1";
  let payload: string | undefined;
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }
  const res = await fetch(API_PREFIX + path, {
    method,
    headers,
    body: payload,
    credentials: "same-origin",
  });
  const text = await res.text();
  if (!res.ok) {
    const info = extractErrorMessage(text);
    throw new HoardApiError(res.status, info?.code ?? "unknown", info?.message ?? `Request failed (${res.status})`);
  }
  return (text ? JSON.parse(text) : undefined) as T;
}

function xhrPut<T>(
  path: string,
  body: Blob,
  contentType: string,
  onProgress?: (loaded: number, total: number) => void,
  signal?: AbortSignal,
): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    if (signal?.aborted) {
      reject(new DOMException("Upload aborted", "AbortError"));
      return;
    }
    const xhr = new XMLHttpRequest();
    xhr.open("PUT", API_PREFIX + path, true);
    xhr.withCredentials = true;
    xhr.setRequestHeader(CSRF_HEADER, "1");
    xhr.setRequestHeader("Content-Type", contentType);

    const onAbort = () => xhr.abort();
    signal?.addEventListener("abort", onAbort, { once: true });
    const cleanup = () => signal?.removeEventListener("abort", onAbort);

    if (onProgress) {
      xhr.upload.onprogress = (ev) => onProgress(ev.loaded, ev.lengthComputable ? ev.total : body.size);
    }
    xhr.onabort = () => {
      cleanup();
      reject(new DOMException("Upload aborted", "AbortError"));
    };
    xhr.onerror = () => {
      cleanup();
      reject(new HoardApiError(0, "network", "Network error while uploading."));
    };
    xhr.onload = () => {
      cleanup();
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve((xhr.responseText ? JSON.parse(xhr.responseText) : undefined) as T);
        } catch {
          reject(new HoardApiError(xhr.status, "invalid_response", "Invalid server response."));
        }
        return;
      }
      const info = extractErrorMessage(xhr.responseText);
      reject(new HoardApiError(xhr.status, info?.code ?? "unknown", info?.message ?? `Upload failed (${xhr.status}).`));
    };
    xhr.send(body);
  });
}

async function uploadFile(
  file: File,
  opts?: { ttl?: string; chunkSizeBytes?: number; signal?: AbortSignal; onProgress?: (p: UploadProgress) => void },
): Promise<{ file: FileItem }> {
  const chunkLimit = opts?.chunkSizeBytes && opts.chunkSizeBytes > 0 ? opts.chunkSizeBytes : DEFAULT_CHUNK_BYTES;
  const contentType = file.type || "application/octet-stream";

  if (file.size <= chunkLimit) {
    const q = opts?.ttl ? `?ttl=${encodeURIComponent(opts.ttl)}` : "";
    const path = `/files/upload/${encodeURIComponent(file.name || "file")}${q}`;
    return xhrPut<{ file: FileItem }>(
      path,
      file,
      contentType,
      opts?.onProgress ? (loaded, total) => opts.onProgress?.({ loaded, total }) : undefined,
      opts?.signal,
    );
  }

  const init = await req<{ uploadId: string; chunkSize: number }>("POST", "/files/uploads", {
    filename: file.name || "file",
    size: file.size,
    contentType,
    ttl: opts?.ttl ?? "",
  });
  const chunkSize = Math.max(1, init.chunkSize || chunkLimit);
  const totalChunks = Math.ceil(file.size / chunkSize);

  try {
    let uploaded = 0;
    for (let i = 0; i < totalChunks; i++) {
      const slice = file.slice(i * chunkSize, Math.min(file.size, (i + 1) * chunkSize));
      for (let attempt = 0; ; attempt++) {
        try {
          await xhrPut<{ index: number; bytes: number }>(
            `/files/uploads/${encodeURIComponent(init.uploadId)}/chunks/${i}`,
            slice,
            "application/octet-stream",
            opts?.onProgress
              ? (loaded) =>
                  opts.onProgress?.({
                    loaded: Math.min(file.size, uploaded + loaded),
                    total: file.size,
                    chunkIndex: i,
                    totalChunks,
                  })
              : undefined,
            opts?.signal,
          );
          break;
        } catch (err) {
          const retryable = err instanceof HoardApiError && (err.status === 0 || err.status >= 500);
          if (!retryable || attempt >= CHUNK_RETRIES - 1 || opts?.signal?.aborted) throw err;
          await new Promise((r) => setTimeout(r, 400 * (attempt + 1)));
        }
      }
      uploaded += slice.size;
      opts?.onProgress?.({ loaded: uploaded, total: file.size, chunkIndex: i + 1, totalChunks });
    }
    return await req<{ file: FileItem }>("POST", `/files/uploads/${encodeURIComponent(init.uploadId)}/complete`, {
      chunks: totalChunks,
    });
  } catch (err) {
    void req("DELETE", `/files/uploads/${encodeURIComponent(init.uploadId)}`).catch(() => {});
    throw err;
  }
}

export const api = {
  config: () => req<ServerConfig>("GET", "/config"),
  me: () => req<Me>("GET", "/me"),
  signUp: (b: { name: string; email: string; password: string }) => req<{ user: User }>("POST", "/auth/sign-up", b),
  signIn: (b: { email: string; password: string }) => req<{ user: User }>("POST", "/auth/sign-in", b),
  signOut: () => req<{ ok: boolean }>("POST", "/auth/sign-out"),
  updateSettings: (defaultFileTtl: string) =>
    req<{ defaultFileTtl: string }>("PATCH", "/me/settings", { defaultFileTtl }),
  listKeys: () => req<{ apiKeys: ApiKey[] }>("GET", "/api-keys"),
  createKey: (name: string) => req<{ apiKey: ApiKey; key: string }>("POST", "/api-keys", { name }),
  revokeKey: (id: string) => req<{ ok: boolean }>("DELETE", `/api-keys/${encodeURIComponent(id)}`),
  listFiles: () => req<FilesResponse>("GET", "/files"),
  uploadFile,
  uploadThumb: async (id: string, blob: Blob): Promise<{ thumbUrl: string }> => {
    const res = await fetch(`${API_PREFIX}/thumbs/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: {
        [CSRF_HEADER]: "1",
        "Content-Type": blob.type || "image/jpeg",
      },
      body: blob,
      credentials: "same-origin",
    });
    if (!res.ok) throw new HoardApiError(res.status, "thumb_upload_failed", `Thumbnail upload failed (${res.status})`);
    return (await res.json()) as { thumbUrl: string };
  },
  updateExpiry: (id: string, ttl: string) =>
    req<{ file: FileItem }>("PATCH", `/files/${encodeURIComponent(id)}`, { ttl }),
  deleteFile: (id: string) => req<{ ok: boolean }>("DELETE", `/files/${encodeURIComponent(id)}`),
};
