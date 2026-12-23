import {
  ChevronDown,
  CircleAlert,
  Clock,
  ExternalLink,
  Film,
  Play,
  Search,
  Sparkles,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { toast } from "sonner";

import { api, humanError, type FileItem, type ServerConfig, type UploadProgress, type User } from "./api";
import { CinemaPreviewStage, FileExpirySelect, FileFallbackGlyph } from "./PreviewStage";
import { BTN_ICON_GHOST, BTN_ICON_OUTLINE, BTN_PRIMARY, CopyButton, INPUT_CLASS, InlineConfirm } from "./ui";
import {
  allowedTtlOptions,
  cn,
  fileExtension,
  formatBytes,
  formatTtlLabel,
  matchesFilter,
  mediaKind,
  percentUsed,
  relativeTime,
  withViewTransition,
  type MediaFilter,
  type TtlOption,
} from "./util";

interface ActiveUpload {
  id: string;
  filename: string;
  contentType: string;
  previewUrl: string | null;
  size: number;
  loaded: number;
  chunkIndex?: number;
  totalChunks?: number;
  error?: string;
  controller: AbortController;
}

const DEFAULT_TTL = "__default__";

function isFileDrag(dt: DataTransfer | null): boolean {
  if (!dt) return false;
  if (dt.types && Array.from(dt.types).includes("Files")) return true;
  return Boolean(dt.files && dt.files.length > 0);
}

function extractDroppedFiles(dt: DataTransfer | null): { files: File[]; hadDirectory: boolean } {
  if (!dt) return { files: [], hadDirectory: false };
  const files: File[] = [];
  let hadDirectory = false;
  if (dt.items && dt.items.length > 0) {
    for (const item of Array.from(dt.items)) {
      if (item.kind !== "file") continue;
      const entry = typeof item.webkitGetAsEntry === "function" ? item.webkitGetAsEntry() : null;
      if (entry?.isDirectory) {
        hadDirectory = true;
        continue;
      }
      const f = item.getAsFile();
      if (f) files.push(f);
    }
    if (files.length > 0 || hadDirectory) return { files, hadDirectory };
  }
  return { files: Array.from(dt.files ?? []), hadDirectory: false };
}

const MAX_POSTER_CACHE = 200;
const MAX_CONCURRENT_THUMBS = 2;
const videoPosterCache = new Map<string, string>();
const failedPosterIds = new Set<string>();

interface ThumbTask {
  id: string;
  url: string;
  onDone: (poster: string | null) => void;
  abort?: () => void;
}

const thumbPending: ThumbTask[] = [];
const thumbRunning = new Set<ThumbTask>();
let thumbPaused = false;

function runThumbTask(task: ThumbTask): void {
  thumbRunning.add(task);
  let finished = false;
  const video = document.createElement("video");
  video.muted = true;
  video.playsInline = true;
  video.preload = "metadata";
  video.crossOrigin = "anonymous";

  let timer = 0;
  const cleanup = () => {
    window.clearTimeout(timer);
    video.onloadedmetadata = null;
    video.onloadeddata = null;
    video.onseeked = null;
    video.onerror = null;
    video.pause();
    video.removeAttribute("src");
    video.load();
  };

  const finish = (poster: string | null, failed = false) => {
    if (finished) return;
    finished = true;
    cleanup();
    thumbRunning.delete(task);
    if (poster) {
      if (videoPosterCache.size >= MAX_POSTER_CACHE) {
        const oldest = videoPosterCache.keys().next().value;
        if (oldest) videoPosterCache.delete(oldest);
      }
      videoPosterCache.set(task.id, poster);
      task.onDone(poster);
    } else if (failed) {
      failedPosterIds.add(task.id);
      task.onDone(null);
    }
    drainThumbQueue();
  };

  task.abort = () => {
    if (finished) return;
    finished = true;
    cleanup();
    thumbRunning.delete(task);
    // Re-queue at front so it resumes once the preview closes.
    thumbPending.unshift(task);
  };

  const capture = () => {
    if (finished || video.videoWidth === 0 || video.videoHeight === 0) return;
    try {
      const targetW = Math.min(480, video.videoWidth);
      const targetH = Math.max(1, Math.round((video.videoHeight / video.videoWidth) * targetW));
      const canvas = document.createElement("canvas");
      canvas.width = targetW;
      canvas.height = targetH;
      const ctx = canvas.getContext("2d");
      if (!ctx) {
        finish(null, true);
        return;
      }
      ctx.drawImage(video, 0, 0, targetW, targetH);
      const dataUrl = canvas.toDataURL("image/jpeg", 0.76);
      finish(dataUrl);
      canvas.toBlob(
        (blob) => {
          if (blob && blob.size > 0 && blob.size <= 250 * 1024) {
            void api.uploadThumb(task.id, blob).catch(() => {});
          }
        },
        "image/jpeg",
        0.76,
      );
    } catch {
      finish(null, true);
    }
  };

  video.onloadedmetadata = () => {
    if (finished) return;
    if (video.readyState >= 2 && video.videoWidth > 0) {
      capture();
      return;
    }
    try {
      video.currentTime =
        Number.isFinite(video.duration) && video.duration > 0 ? Math.min(0.1, video.duration * 0.05) : 0.01;
    } catch {
      // Wait for loadeddata if seeking fails.
    }
  };
  video.onloadeddata = capture;
  video.onseeked = capture;
  video.onerror = () => finish(null, true);
  timer = window.setTimeout(() => finish(null, true), 8000);
  video.src = `${task.url}#t=0.001`;
}

function drainThumbQueue(): void {
  if (thumbPaused) return;
  while (thumbRunning.size < MAX_CONCURRENT_THUMBS && thumbPending.length > 0) {
    const next = thumbPending.shift();
    if (!next) break;
    if (videoPosterCache.has(next.id)) {
      next.onDone(videoPosterCache.get(next.id) ?? null);
      continue;
    }
    if (failedPosterIds.has(next.id)) {
      next.onDone(null);
      continue;
    }
    runThumbTask(next);
  }
}

function enqueueThumb(task: ThumbTask): () => void {
  thumbPending.push(task);
  drainThumbQueue();
  return () => {
    const idx = thumbPending.indexOf(task);
    if (idx >= 0) thumbPending.splice(idx, 1);
    if (thumbRunning.has(task)) {
      task.abort?.();
      const requeued = thumbPending.indexOf(task);
      if (requeued >= 0) thumbPending.splice(requeued, 1);
      drainThumbQueue();
    }
  };
}

function pauseThumbQueue(): void {
  thumbPaused = true;
  for (const task of Array.from(thumbRunning)) {
    task.abort?.();
  }
}

function resumeThumbQueue(): void {
  if (!thumbPaused) return;
  thumbPaused = false;
  drainThumbQueue();
}

export function FilesView({ config, user }: { config: ServerConfig; user: User }) {
  const [files, setFiles] = useState<FileItem[]>([]);
  const [storageBytes, setStorageBytes] = useState(0);
  const [limitBytes, setLimitBytes] = useState(config.maxStorageBytes);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [ttlChoice, setTtlChoice] = useState(DEFAULT_TTL);
  const [dragging, setDragging] = useState(false);
  const [uploads, setUploads] = useState<ActiveUpload[]>([]);
  const [justUploadedId, setJustUploadedId] = useState<string | null>(null);
  const [filter, setFilter] = useState<MediaFilter>("all");
  const [search, setSearch] = useState("");
  const [previewId, setPreviewId] = useState<string | null>(null);
  const [morphId, setMorphId] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());

  const fileInputRef = useRef<HTMLInputElement>(null);
  const dragDepth = useRef(0);
  const freshTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => {
    let cancelled = false;
    api
      .listFiles()
      .then((res) => {
        if (cancelled) return;
        setFiles(res.files);
        setStorageBytes(res.storageBytes);
        setLimitBytes(res.limitBytes);
        setLoadError(null);
      })
      .catch((err) => {
        if (!cancelled) setLoadError(humanError(err, "Files could not be loaded."));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    const tick = window.setInterval(() => setNow(Date.now()), 60_000);
    return () => {
      cancelled = true;
      window.clearInterval(tick);
      clearTimeout(freshTimer.current);
    };
  }, []);

  const ttlOptions = useMemo(() => allowedTtlOptions(config), [config]);
  const defaultTtlLabel = formatTtlLabel(user.defaultFileTtl || config.defaultFileTtl || "3d");

  const removeUpload = useCallback((id: string) => {
    setUploads((prev) => {
      const hit = prev.find((u) => u.id === id);
      if (hit?.previewUrl) URL.revokeObjectURL(hit.previewUrl);
      return prev.filter((u) => u.id !== id);
    });
  }, []);

  const startUploads = useCallback(
    (incoming: File[]) => {
      const ttl = ttlChoice === DEFAULT_TTL ? undefined : ttlChoice;
      const chunkSizeBytes = config.chunkSizeBytes || 50 * 1024 * 1024;
      const maxBytes = config.maxFileUploadBytes || 5 * 1024 * 1024 * 1024;

      const batch: { file: File; entry: ActiveUpload }[] = [];
      for (const file of incoming) {
        if (file.size > maxBytes) {
          toast.error(`${file.name} exceeds the ${formatBytes(maxBytes)} upload limit.`);
          continue;
        }
        const kind = mediaKind(file.type || "");
        batch.push({
          file,
          entry: {
            id: `up-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
            filename: file.name || "pasted-file",
            contentType: file.type || "application/octet-stream",
            previewUrl: kind === "image" || kind === "video" ? URL.createObjectURL(file) : null,
            size: file.size,
            loaded: 0,
            controller: new AbortController(),
          },
        });
      }
      if (batch.length === 0) return;

      withViewTransition(() => setUploads((prev) => [...batch.map((b) => b.entry), ...prev]));

      for (const { file, entry } of batch) {
        void (async () => {
          try {
            const res = await api.uploadFile(file, {
              ttl,
              chunkSizeBytes,
              signal: entry.controller.signal,
              onProgress: (p: UploadProgress) =>
                setUploads((prev) =>
                  prev.map((u) =>
                    u.id === entry.id
                      ? { ...u, loaded: p.loaded, chunkIndex: p.chunkIndex, totalChunks: p.totalChunks }
                      : u,
                  ),
                ),
            });
            withViewTransition(() => {
              removeUpload(entry.id);
              setFiles((old) => [res.file, ...old.filter((f) => f.id !== res.file.id)]);
              setStorageBytes((prev) => prev + res.file.size);
              setJustUploadedId(res.file.id);
            });
            clearTimeout(freshTimer.current);
            freshTimer.current = setTimeout(() => setJustUploadedId(null), 2200);
            toast.success(`Uploaded ${res.file.filename}`, {
              action: {
                label: "Copy link",
                onClick: () =>
                  void navigator.clipboard.writeText(res.file.url).catch(() => toast.error("Copy failed.")),
              },
            });
          } catch (err) {
            if (entry.controller.signal.aborted) {
              withViewTransition(() => removeUpload(entry.id));
              return;
            }
            const msg = humanError(err, "Upload failed.");
            setUploads((prev) => prev.map((u) => (u.id === entry.id ? { ...u, error: msg } : u)));
          }
        })();
      }
    },
    [ttlChoice, config.chunkSizeBytes, config.maxFileUploadBytes, removeUpload],
  );

  useEffect(() => {
    const onPaste = (e: ClipboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.isContentEditable)) return;
      const items = Array.from(e.clipboardData?.files ?? []);
      if (items.length === 0) return;
      e.preventDefault();
      const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
      startUploads(
        items.map((f, i) => {
          if (f.name && f.name !== "image.png") return f;
          const ext = f.type.split("/")[1]?.replace(/[^a-z0-9]/gi, "") || "bin";
          return new File([f], `paste-${stamp}${items.length > 1 ? `-${i + 1}` : ""}.${ext}`, { type: f.type });
        }),
      );
    };
    window.addEventListener("paste", onPaste);
    return () => window.removeEventListener("paste", onPaste);
  }, [startUploads]);

  useEffect(() => {
    const resetDrag = () => {
      dragDepth.current = 0;
      setDragging(false);
    };
    const onDragEnter = (e: globalThis.DragEvent) => {
      if (!isFileDrag(e.dataTransfer)) return;
      e.preventDefault();
      dragDepth.current += 1;
      setDragging(true);
    };
    const onDragOver = (e: globalThis.DragEvent) => {
      if (!isFileDrag(e.dataTransfer)) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
      setDragging(true);
    };
    const onDragLeave = (e: globalThis.DragEvent) => {
      if (!isFileDrag(e.dataTransfer)) return;
      dragDepth.current = Math.max(0, dragDepth.current - 1);
      const leftViewport =
        e.relatedTarget === null &&
        (e.clientX <= 0 || e.clientY <= 0 || e.clientX >= window.innerWidth || e.clientY >= window.innerHeight);
      if (dragDepth.current === 0 || leftViewport) {
        resetDrag();
      }
    };
    const onDrop = (e: globalThis.DragEvent) => {
      if (!isFileDrag(e.dataTransfer)) return;
      e.preventDefault();
      resetDrag();
      const { files: dropped, hadDirectory } = extractDroppedFiles(e.dataTransfer);
      if (dropped.length > 0) {
        setPreviewId(null);
        setMorphId(null);
        startUploads(dropped);
      } else if (hadDirectory) {
        toast.error("Drop individual files — folders aren't supported yet.");
      }
    };

    window.addEventListener("dragenter", onDragEnter, true);
    window.addEventListener("dragover", onDragOver, true);
    window.addEventListener("dragleave", onDragLeave, true);
    window.addEventListener("drop", onDrop, true);
    window.addEventListener("dragend", resetDrag, true);
    window.addEventListener("blur", resetDrag);
    return () => {
      window.removeEventListener("dragenter", onDragEnter, true);
      window.removeEventListener("dragover", onDragOver, true);
      window.removeEventListener("dragleave", onDragLeave, true);
      window.removeEventListener("drop", onDrop, true);
      window.removeEventListener("dragend", resetDrag, true);
      window.removeEventListener("blur", resetDrag);
    };
  }, [startUploads]);

  const allFiles = useMemo(() => files.filter((f) => f.expiresAt === null || f.expiresAt > now), [files, now]);
  const counts = useMemo(() => {
    let video = 0;
    let image = 0;
    for (const f of allFiles) {
      const k = mediaKind(f.contentType);
      if (k === "video") video++;
      else if (k === "image") image++;
    }
    return { all: allFiles.length, video, image, other: allFiles.length - video - image };
  }, [allFiles]);
  const visibleFiles = useMemo(
    () => allFiles.filter((f) => matchesFilter(f, filter, search)),
    [allFiles, filter, search],
  );

  const previewIndex = useMemo(
    () => (previewId ? visibleFiles.findIndex((f) => f.id === previewId) : -1),
    [previewId, visibleFiles],
  );
  const activePreview = previewIndex >= 0 ? visibleFiles[previewIndex] : null;

  const openPreview = useCallback((id: string) => {
    pauseThumbQueue();
    setMorphId(id);
    requestAnimationFrame(() => withViewTransition(() => setPreviewId(id)));
  }, []);

  useEffect(() => {
    if (!activePreview) resumeThumbQueue();
  }, [activePreview]);

  useEffect(() => () => resumeThumbQueue(), []);

  const closePreview = useCallback(() => {
    if (!previewId) return;
    const id = previewId;
    setMorphId(id);
    withViewTransition(() => setPreviewId(null));
    window.setTimeout(() => setMorphId((cur) => (cur === id ? null : cur)), 450);
  }, [previewId]);

  const stepPreview = useCallback(
    (delta: number) => {
      if (previewIndex < 0 || visibleFiles.length <= 1) return;
      const next = visibleFiles[(previewIndex + delta + visibleFiles.length) % visibleFiles.length];
      if (!next) return;
      setMorphId(next.id);
      withViewTransition(() => setPreviewId(next.id));
    },
    [previewIndex, visibleFiles],
  );

  const handleUpdateExpiry = useCallback(async (id: string, ttl: string) => {
    try {
      const res = await api.updateExpiry(id, ttl);
      setFiles((old) => old.map((f) => (f.id === res.file.id ? res.file : f)));
      toast.success("Expiry updated.");
    } catch (err) {
      toast.error(humanError(err, "Could not update expiry."));
    }
  }, []);

  const handleDelete = useCallback(
    async (id: string) => {
      const prevFiles = files;
      const prevStorage = storageBytes;
      const hit = files.find((f) => f.id === id);
      if (previewId === id) {
        setPreviewId(null);
        setMorphId(null);
      }
      withViewTransition(() => {
        setFiles((old) => old.filter((f) => f.id !== id));
        if (hit) setStorageBytes((s) => Math.max(0, s - hit.size));
      });
      try {
        await api.deleteFile(id);
        videoPosterCache.delete(id);
        failedPosterIds.delete(id);
      } catch (err) {
        setFiles(prevFiles);
        setStorageBytes(prevStorage);
        toast.error(humanError(err, "Could not delete file."));
      }
    },
    [files, storageBytes, previewId],
  );

  const onCardChangeExpiry = useCallback(
    (id: string, ttl: string) => {
      void handleUpdateExpiry(id, ttl);
    },
    [handleUpdateExpiry],
  );

  const onCardDelete = useCallback(
    (id: string) => {
      void handleDelete(id);
    },
    [handleDelete],
  );

  const pct = limitBytes > 0 ? percentUsed(storageBytes, limitBytes) : 0;
  const hasItems = allFiles.length > 0 || uploads.length > 0;
  const compact = hasItems;

  return (
    <>
      <div inert={Boolean(activePreview) || undefined} className="flex flex-col gap-6">
        <header className="flex flex-wrap items-end justify-between gap-4">
          <div className="space-y-1">
            <div className="flex items-center gap-2.5">
              <h1 className="text-2xl font-semibold tracking-tight">Files</h1>
              {allFiles.length > 0 ? (
                <span className="rounded-full bg-secondary px-2.5 py-0.5 font-mono text-xs font-medium text-secondary-foreground tabular-nums">
                  {allFiles.length}
                </span>
              ) : null}
            </div>
            <p className="text-sm text-muted-foreground">Drop, pick, or paste media for instant shareable links.</p>
          </div>
          {limitBytes > 0 ? (
            <div className="flex items-center gap-3 rounded-full border bg-card/80 px-3.5 py-1.5 text-xs text-muted-foreground">
              <span className="tabular-nums">
                <strong className="font-medium text-foreground">{formatBytes(storageBytes)}</strong> /{" "}
                {formatBytes(limitBytes)}
              </span>
              <span
                className="h-1.5 w-20 overflow-hidden rounded-full bg-muted"
                role="meter"
                aria-label="Storage used"
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={pct}
              >
                <span
                  className={cn("block h-full rounded-full", pct >= 90 ? "bg-destructive" : "bg-primary")}
                  style={{ width: `${pct}%`, transition: "width var(--dur-base) var(--ease)" }}
                />
              </span>
            </div>
          ) : null}
        </header>

        <input
          ref={fileInputRef}
          type="file"
          multiple
          className="sr-only"
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => {
            const picked = Array.from(e.target.files ?? []);
            e.target.value = "";
            startUploads(picked);
          }}
        />

        {/* Adaptive Dropzone: full hero when empty, sleek compact bar once files exist */}
        <div
          data-dragging={dragging ? "true" : "false"}
          className={cn(
            "dropzone-surface relative overflow-hidden rounded-2xl border border-dashed transition-[border-color,box-shadow] duration-[var(--dur-fast)] ease-[var(--ease)]",
            compact
              ? "border-border/90 px-5 py-4 hover:border-primary/45"
              : "border-border/90 px-6 py-12 hover:border-primary/45",
          )}
        >
          {compact ? (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-3">
                <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-primary/15 text-primary">
                  <Upload className="size-4" aria-hidden="true" />
                </span>
                <div className="min-w-0">
                  <p className="text-sm font-medium">Drop files anywhere or paste from clipboard</p>
                  <p className="text-xs text-muted-foreground">
                    Auto-chunks large videos
                    {config.maxFileUploadBytes ? ` up to ${formatBytes(config.maxFileUploadBytes)}` : ""}.
                  </p>
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <UploadExpirySelect
                  value={ttlChoice}
                  onChange={setTtlChoice}
                  defaultLabel={defaultTtlLabel}
                  options={ttlOptions}
                />
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className={cn(BTN_PRIMARY, "h-9 px-4 text-xs")}
                >
                  <Upload className="size-3.5" />
                  Choose files
                </button>
              </div>
            </div>
          ) : (
            <div className="flex flex-col items-center gap-4 text-center">
              <div
                className={cn(
                  "flex size-14 items-center justify-center rounded-2xl border border-primary/25 bg-primary/15 text-primary",
                  dragging && "animate-float-bob",
                )}
              >
                <Upload className="size-6" aria-hidden="true" />
              </div>
              <div className="space-y-1.5">
                <p className="text-lg font-semibold tracking-tight">
                  {dragging ? "Release to upload right here" : "Drop videos, photos, or any file"}
                </p>
                <p className="text-sm text-muted-foreground">
                  Paste screenshots with{" "}
                  <kbd className="rounded-md border bg-muted px-1.5 py-0.5 font-mono text-[11px] text-foreground">
                    ⌘V
                  </kbd>
                  . Large videos stream in chunks automatically.
                </p>
              </div>
              <div className="flex flex-wrap items-center justify-center gap-2.5 pt-1">
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className={cn(BTN_PRIMARY, "h-10 px-6")}
                >
                  <Upload className="size-4" />
                  Choose files
                </button>
                <UploadExpirySelect
                  value={ttlChoice}
                  onChange={setTtlChoice}
                  defaultLabel={defaultTtlLabel}
                  options={ttlOptions}
                />
              </div>
            </div>
          )}
        </div>

        {/* Filter Pills + Search */}
        {allFiles.length > 0 ? (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div
              className="inline-flex items-center gap-1 rounded-full border bg-card/80 p-1"
              role="group"
              aria-label="Filter by type"
            >
              {(
                [
                  ["all", "All", counts.all],
                  ["video", "Videos", counts.video],
                  ["image", "Images", counts.image],
                  ["other", "Other", counts.other],
                ] as const
              ).map(([key, label, count]) => {
                const active = filter === key;
                return (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={active}
                    onClick={() => key !== filter && withViewTransition(() => setFilter(key))}
                    className={cn(
                      "relative inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50",
                      active ? "text-primary-foreground" : "text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {active ? (
                      <span
                        aria-hidden="true"
                        style={{ viewTransitionName: "filter-pill" }}
                        className="absolute inset-0 rounded-full bg-primary"
                      />
                    ) : null}
                    <span className="relative z-10">{label}</span>
                    <span
                      className={cn(
                        "relative z-10 font-mono text-[11px] tabular-nums",
                        active ? "text-primary-foreground/75" : "text-muted-foreground/70",
                      )}
                    >
                      {count}
                    </span>
                  </button>
                );
              })}
            </div>
            <div className="relative min-w-52 flex-1 sm:max-w-xs">
              <Search
                className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground"
                aria-hidden="true"
              />
              <input
                type="search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search files…"
                aria-label="Search files"
                className={cn(INPUT_CLASS, "rounded-full pl-9")}
              />
            </div>
          </div>
        ) : null}

        {/* Media Grid */}
        {loadError ? (
          <div
            role="alert"
            className="flex items-center gap-2 rounded-2xl border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm text-destructive"
          >
            <CircleAlert className="size-4 shrink-0" />
            <span>{loadError}</span>
          </div>
        ) : loading ? (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3" aria-busy="true" aria-label="Loading files">
            {[0, 1, 2].map((i) => (
              <div key={i} className="h-64 animate-pulse rounded-2xl border bg-card/60" />
            ))}
          </div>
        ) : !hasItems ? (
          <div className="flex min-h-40 flex-col items-center justify-center gap-2 rounded-2xl border border-dashed bg-card/30 p-8 text-center">
            <div className="flex size-10 items-center justify-center rounded-lg bg-muted text-muted-foreground">
              <Film className="size-5" />
            </div>
            <p className="text-base font-medium">Your hoard is empty</p>
            <p className="max-w-sm text-sm text-muted-foreground">
              Every file you drop above appears right here with instant preview and a copyable link.
            </p>
          </div>
        ) : visibleFiles.length === 0 && uploads.length === 0 ? (
          <div className="flex min-h-40 flex-col items-center justify-center gap-1 rounded-2xl border border-dashed bg-card/30 p-8 text-center">
            <p className="text-base font-medium">No matching files</p>
            <p className="text-sm text-muted-foreground">Try switching filters or clearing your search.</p>
          </div>
        ) : (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {uploads.map((u) => (
              <UploadingCard
                key={u.id}
                upload={u}
                onCancel={() => (u.error ? withViewTransition(() => removeUpload(u.id)) : u.controller.abort())}
              />
            ))}
            {visibleFiles.map((file) => (
              <FileCard
                key={file.id}
                file={file}
                isFresh={justUploadedId === file.id}
                isMorphTarget={morphId === file.id && previewId !== file.id}
                isHiddenBehindStage={previewId === file.id}
                ttlOptions={ttlOptions}
                onPreview={openPreview}
                onChangeExpiry={onCardChangeExpiry}
                onDelete={onCardDelete}
              />
            ))}
          </div>
        )}
      </div>

      {dragging
        ? createPortal(
            <div
              aria-hidden="true"
              className="pointer-events-none fixed inset-0 z-50 flex items-center justify-center bg-background/80 p-6 backdrop-blur-sm"
            >
              <div
                data-dragging="true"
                className="dropzone-surface flex w-full max-w-lg flex-col items-center gap-4 rounded-3xl border-2 border-dashed border-primary bg-card/95 px-8 py-14 text-center shadow-2xl"
              >
                <div className="animate-float-bob flex size-16 items-center justify-center rounded-2xl border border-primary/35 bg-primary/15 text-primary">
                  <Upload className="size-7" aria-hidden="true" />
                </div>
                <div className="space-y-1.5">
                  <p className="text-xl font-semibold tracking-tight">Drop anywhere to upload</p>
                  <p className="text-sm text-muted-foreground">
                    Expiry:{" "}
                    <span className="font-medium text-foreground">
                      {ttlChoice === DEFAULT_TTL ? `Default (${defaultTtlLabel})` : formatTtlLabel(ttlChoice)}
                    </span>
                  </p>
                </div>
              </div>
            </div>,
            document.body,
          )
        : null}

      {activePreview
        ? createPortal(
            <CinemaPreviewStage
              file={activePreview}
              poster={activePreview.thumbUrl ?? videoPosterCache.get(activePreview.id)}
              index={previewIndex}
              total={visibleFiles.length}
              ttlOptions={ttlOptions}
              onClose={closePreview}
              onPrev={() => stepPreview(-1)}
              onNext={() => stepPreview(1)}
              onChangeExpiry={(ttl) => void handleUpdateExpiry(activePreview.id, ttl)}
              onDelete={() => void handleDelete(activePreview.id)}
            />,
            document.body,
          )
        : null}
    </>
  );
}

function UploadExpirySelect({
  value,
  onChange,
  defaultLabel,
  options,
}: {
  value: string;
  onChange: (v: string) => void;
  defaultLabel: string;
  options: TtlOption[];
}) {
  return (
    <div className="relative inline-flex items-center rounded-full border bg-card/90 pr-7 pl-3">
      <Clock className="size-3.5 shrink-0 text-primary" aria-hidden="true" />
      <select
        aria-label="File expiry"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-8 appearance-none bg-transparent pl-1.5 text-xs font-medium text-foreground outline-none"
      >
        <option value={DEFAULT_TTL}>Default ({defaultLabel})</option>
        {options.map((opt) => (
          <option key={opt.value} value={opt.value}>
            {opt.label}
          </option>
        ))}
      </select>
      <ChevronDown
        className="pointer-events-none absolute right-2.5 size-3.5 text-muted-foreground"
        aria-hidden="true"
      />
    </div>
  );
}

function UploadingCard({ upload: u, onCancel }: { upload: ActiveUpload; onCancel: () => void }) {
  const kind = mediaKind(u.contentType);
  const percent = u.size > 0 ? Math.min(100, Math.round((u.loaded / u.size) * 100)) : 100;

  return (
    <article
      style={{ viewTransitionName: `file-card-${u.id}` }}
      className={cn(
        "relative flex flex-col overflow-hidden rounded-2xl border bg-card",
        u.error ? "border-destructive/60" : "border-primary/45",
      )}
    >
      <div className="relative flex aspect-video w-full items-center justify-center overflow-hidden bg-muted">
        {u.previewUrl && kind === "image" ? (
          <img src={u.previewUrl} alt={u.filename} className="size-full object-cover opacity-55 blur-[1px]" />
        ) : u.previewUrl && kind === "video" ? (
          <video
            src={u.previewUrl}
            muted
            playsInline
            preload="metadata"
            className="size-full object-cover opacity-55"
          />
        ) : null}
        <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 bg-background/60 p-4 backdrop-blur-xs">
          {u.error ? (
            <>
              <CircleAlert className="size-6 text-destructive" aria-hidden="true" />
              <p className="line-clamp-2 text-center text-xs text-destructive">{u.error}</p>
            </>
          ) : (
            <>
              <span className="font-mono text-xl font-semibold text-primary tabular-nums">{percent}%</span>
              <div className="h-1.5 w-36 overflow-hidden rounded-full bg-muted">
                <div
                  className="h-full rounded-full bg-primary"
                  style={{ width: `${percent}%`, transition: "width var(--dur-fast) var(--ease)" }}
                />
              </div>
              <span className="text-[11px] text-muted-foreground tabular-nums">
                {formatBytes(u.loaded)} / {formatBytes(u.size)}
                {u.totalChunks && u.totalChunks > 1
                  ? ` · chunk ${Math.min((u.chunkIndex ?? 0) + 1, u.totalChunks)}/${u.totalChunks}`
                  : ""}
              </span>
            </>
          )}
        </div>
      </div>
      <div className="flex items-center justify-between gap-2 p-3.5">
        <div className="min-w-0">
          <div className="truncate text-sm font-medium">{u.filename}</div>
          <div className="text-xs text-muted-foreground">{u.error ? "Upload failed" : "Uploading…"}</div>
        </div>
        <button
          type="button"
          className={BTN_ICON_GHOST}
          aria-label={u.error ? `Dismiss ${u.filename}` : `Cancel ${u.filename}`}
          onClick={onCancel}
        >
          <X className="size-4" />
        </button>
      </div>
    </article>
  );
}

function VideoThumb({
  fileId,
  url,
  thumbUrl,
  filename,
}: {
  fileId: string;
  url: string;
  thumbUrl?: string;
  filename: string;
}) {
  const hostRef = useRef<HTMLDivElement>(null);
  const [captured, setCaptured] = useState<string | null>(() => videoPosterCache.get(fileId) ?? null);
  const [thumbFailed, setThumbFailed] = useState(false);
  const [inView, setInView] = useState(false);

  const poster = (!thumbFailed ? thumbUrl : undefined) ?? captured;

  useEffect(() => {
    if (poster || failedPosterIds.has(fileId)) return;
    const node = hostRef.current;
    if (!node || typeof IntersectionObserver === "undefined") {
      setInView(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setInView(true);
          observer.disconnect();
        }
      },
      { rootMargin: "160px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [fileId, poster]);

  useEffect(() => {
    if (!inView || poster || failedPosterIds.has(fileId)) return;
    return enqueueThumb({
      id: fileId,
      url,
      onDone: (next) => {
        if (next) setCaptured(next);
      },
    });
  }, [inView, fileId, url, poster]);

  return (
    <div ref={hostRef} className="relative flex size-full items-center justify-center bg-muted">
      {poster ? (
        <img
          src={poster}
          alt={filename}
          loading="lazy"
          onError={() => {
            if (thumbUrl && !thumbFailed) setThumbFailed(true);
          }}
          className="size-full object-cover transition-transform duration-[var(--dur-base)] ease-[var(--ease)] group-hover:scale-[1.03]"
        />
      ) : (
        <Film className="size-8 text-muted-foreground/35" aria-hidden="true" />
      )}
      <span className="absolute flex size-12 items-center justify-center rounded-full border border-primary/40 bg-background/85 text-primary shadow-md backdrop-blur-xs transition-transform duration-[var(--dur-fast)] ease-[var(--ease)] group-hover:scale-110">
        <Play className="size-5 translate-x-0.5 fill-current" aria-hidden="true" />
      </span>
    </div>
  );
}

const FileCard = memo(function FileCard({
  file,
  isFresh,
  isMorphTarget,
  isHiddenBehindStage,
  ttlOptions,
  onPreview,
  onChangeExpiry,
  onDelete,
}: {
  file: FileItem;
  isFresh: boolean;
  isMorphTarget: boolean;
  isHiddenBehindStage: boolean;
  ttlOptions: TtlOption[];
  onPreview: (id: string) => void;
  onChangeExpiry: (id: string, ttl: string) => void;
  onDelete: (id: string) => void;
}) {
  const kind = mediaKind(file.contentType);

  return (
    <article
      className={cn(
        "group flex flex-col overflow-hidden rounded-2xl border bg-card transition-[border-color,box-shadow,transform] duration-[var(--dur-fast)] ease-[var(--ease)] hover:-translate-y-0.5 hover:border-primary/40",
        isFresh && "animate-success-pop border-success/60 ring-2 ring-success/25",
        isHiddenBehindStage && "opacity-0",
      )}
    >
      <button
        type="button"
        onClick={() => onPreview(file.id)}
        aria-label={`Preview ${file.filename}`}
        style={isMorphTarget ? { viewTransitionName: "active-file-media" } : undefined}
        className="relative flex aspect-video w-full items-center justify-center overflow-hidden bg-muted text-muted-foreground outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        {kind === "image" ? (
          <img
            src={file.url}
            alt={file.filename}
            loading="lazy"
            className="size-full object-cover transition-transform duration-[var(--dur-base)] ease-[var(--ease)] group-hover:scale-[1.03]"
          />
        ) : kind === "video" ? (
          <VideoThumb fileId={file.id} url={file.url} thumbUrl={file.thumbUrl} filename={file.filename} />
        ) : (
          <div className="flex flex-col items-center gap-2.5">
            <div className="flex size-14 items-center justify-center rounded-2xl border border-border/70 bg-card/85 shadow-xs transition-transform duration-[var(--dur-fast)] ease-[var(--ease)] group-hover:scale-105">
              <FileFallbackGlyph
                contentType={file.contentType}
                filename={file.filename}
                className="size-7 text-primary/90"
              />
            </div>
            <span className="rounded-full bg-secondary px-2.5 py-0.5 font-mono text-[11px] font-medium text-secondary-foreground">
              {fileExtension(file.filename)}
            </span>
          </div>
        )}
        <div className="pointer-events-none absolute top-2.5 left-2.5 flex items-center gap-1.5">
          {kind === "video" || kind === "image" ? (
            <span className="rounded-full bg-background/80 px-2 py-0.5 font-mono text-[10px] font-medium uppercase tracking-wider text-foreground backdrop-blur-xs">
              {kind === "video" ? "Video" : "Photo"}
            </span>
          ) : null}
          {isFresh ? (
            <span className="inline-flex items-center gap-1 rounded-full bg-success px-2 py-0.5 text-[10px] font-semibold text-primary-foreground">
              <Sparkles className="size-2.5" aria-hidden="true" />
              Live
            </span>
          ) : null}
        </div>
      </button>

      <div className="flex flex-1 flex-col gap-3 p-3.5">
        <div className="min-w-0 space-y-1">
          <div className="flex items-start justify-between gap-2">
            <button
              type="button"
              onClick={() => onPreview(file.id)}
              title={file.filename}
              className="truncate text-left text-sm font-medium underline-offset-4 hover:text-primary hover:underline"
            >
              {file.filename}
            </button>
            <span className="shrink-0 font-mono text-[11px] text-muted-foreground tabular-nums">
              {formatBytes(file.size)}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
            <span>{relativeTime(file.createdAt)}</span>
            <span aria-hidden="true">·</span>
            <FileExpirySelect
              file={file}
              options={ttlOptions}
              variant="inline"
              onChange={(ttl) => onChangeExpiry(file.id, ttl)}
            />
          </div>
        </div>
        <div className="mt-auto flex items-center gap-1.5">
          <CopyButton text={file.url} label="Copy link" className="flex-1" />
          <a
            data-btn="true"
            href={file.url}
            target="_blank"
            rel="noreferrer"
            title="Open in new tab"
            aria-label={`Open ${file.filename} in new tab`}
            className={BTN_ICON_OUTLINE}
          >
            <ExternalLink className="size-3.5" />
          </a>
          <InlineConfirm
            confirmLabel="Delete"
            confirmAriaLabel={`Confirm delete ${file.filename}`}
            onConfirm={() => onDelete(file.id)}
          >
            {(arm) => (
              <button
                type="button"
                aria-label={`Delete ${file.filename}`}
                title="Delete file"
                onClick={arm}
                className={cn(BTN_ICON_GHOST, "hover:bg-destructive/15 hover:text-destructive")}
              >
                <Trash2 className="size-3.5" />
              </button>
            )}
          </InlineConfirm>
        </div>
      </div>
    </article>
  );
});
