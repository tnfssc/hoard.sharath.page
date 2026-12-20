import type { FileItem, UploadProgress } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Badge } from "@hoard/ui/components/ui/badge";
import { Button } from "@hoard/ui/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Input } from "@hoard/ui/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@hoard/ui/components/ui/select";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { formatBytes, percentUsed, relativeTime } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { cn } from "@hoard/ui/lib/utils";
import { runViewTransition } from "@hoard/ui/lib/view-transition";
import { useLiveQuery } from "@tanstack/react-db";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  Check,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Clock,
  Download,
  ExternalLink,
  FileAudio,
  FileIcon,
  FileText,
  Film,
  Image as ImageIcon,
  Play,
  Search,
  Sparkles,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type DragEvent } from "react";
import { createPortal } from "react-dom";
import { toast } from "sonner";

import {
  allowedTtlOptions,
  expiryLabel,
  fileExtension,
  formatTtlLabel,
  matchesFilter,
  mediaKind,
  type MediaFilter,
} from "@/lib/files";
import { configQuery, hoard } from "@/lib/hoard";
import { toastOnFailure, useActiveMembership, useLive } from "@/lib/live";

interface ActiveUpload {
  id: string;
  filename: string;
  contentType: string;
  previewUrl: string | null;
  size: number;
  loaded: number;
  chunkIndex?: number;
  totalChunks?: number;
  status: "uploading" | "error";
  error?: string;
  controller: AbortController;
}

const DEFAULT_TTL_SENTINEL = "__default__";

export function FilesWorkspace() {
  const { files: filesCol, usage: usageCol, quotas: quotasCol } = useLive();
  const org = useActiveMembership();
  const config = useQuery(configQuery).data;

  const filesQ = useLiveQuery((q) => q.from({ f: filesCol }).orderBy(({ f }) => f.createdAt, "desc"));
  const usageQ = useLiveQuery((q) => q.from({ u: usageCol }).findOne());
  const quotaQ = useLiveQuery((q) => q.from({ q: quotasCol }).findOne());

  const [ttlChoice, setTtlChoice] = useState<string>(DEFAULT_TTL_SENTINEL);
  const [dragging, setDragging] = useState(false);
  const [uploads, setUploads] = useState<ActiveUpload[]>([]);
  const [justUploadedId, setJustUploadedId] = useState<string | null>(null);
  const [filter, setFilter] = useState<MediaFilter>("all");
  const [search, setSearch] = useState("");
  const [previewId, setPreviewId] = useState<string | null>(null);
  const [morphId, setMorphId] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());

  const fileInputRef = useRef<HTMLInputElement>(null);
  const dragDepthRef = useRef(0);
  const justUploadedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 60_000);
    return () => window.clearInterval(id);
  }, []);

  useEffect(() => {
    return () => {
      clearTimeout(justUploadedTimer.current);
    };
  }, []);

  const ttlOptions = useMemo(() => allowedTtlOptions(config), [config]);
  const effectiveDefaultTtl = org?.defaultFileTtl || config?.defaultFileTtl || "3d";
  const effectiveDefaultLabel = formatTtlLabel(effectiveDefaultTtl);

  const removeUpload = useCallback((id: string) => {
    setUploads((prev) => {
      const target = prev.find((u) => u.id === id);
      if (target?.previewUrl) URL.revokeObjectURL(target.previewUrl);
      return prev.filter((u) => u.id !== id);
    });
  }, []);

  const startUploads = useCallback(
    (incoming: File[]) => {
      if (incoming.length === 0) return;
      const ttl = ttlChoice === DEFAULT_TTL_SENTINEL ? undefined : ttlChoice;
      const chunkSizeBytes = config?.chunkSizeBytes ?? 50 * 1024 * 1024;
      const maxBytes = config?.maxFileUploadBytes ?? 5 * 1024 * 1024 * 1024;

      const entries: { file: File; entry: ActiveUpload }[] = [];
      for (const file of incoming) {
        if (file.size > maxBytes) {
          toast.error(`${file.name} exceeds the ${formatBytes(maxBytes)} upload limit.`);
          continue;
        }
        const localId = `up-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
        const kind = mediaKind(file.type || "");
        const previewUrl = kind === "image" || kind === "video" ? URL.createObjectURL(file) : null;
        entries.push({
          file,
          entry: {
            id: localId,
            filename: file.name || "pasted-file",
            contentType: file.type || "application/octet-stream",
            previewUrl,
            size: file.size,
            loaded: 0,
            status: "uploading",
            controller: new AbortController(),
          },
        });
      }
      if (entries.length === 0) return;

      // Smoothly glide existing cards aside as the new uploading card lands in slot #1.
      runViewTransition(() => {
        setUploads((prev) => [...entries.map((e) => e.entry), ...prev]);
      });

      for (const { file, entry } of entries) {
        void (async () => {
          try {
            const res = await hoard.files.upload(file, {
              ttl,
              chunkSizeBytes,
              signal: entry.controller.signal,
              onProgress: (p: UploadProgress) => {
                setUploads((prev) =>
                  prev.map((u) =>
                    u.id === entry.id
                      ? { ...u, loaded: p.loaded, chunkIndex: p.chunkIndex, totalChunks: p.totalChunks }
                      : u,
                  ),
                );
              },
            });
            await filesCol.utils.awaitTxId(res.txid);
            runViewTransition(() => {
              removeUpload(entry.id);
              setJustUploadedId(res.file.id);
            });
            clearTimeout(justUploadedTimer.current);
            justUploadedTimer.current = setTimeout(() => setJustUploadedId(null), 2200);
            toast.success(`Uploaded ${res.file.filename}`, {
              action: {
                label: "Copy link",
                onClick: () => {
                  void navigator.clipboard.writeText(res.file.url).catch(() => {
                    toast.error("Copy failed. Use the Copy button on the file card.");
                  });
                },
              },
            });
          } catch (err) {
            if (entry.controller.signal.aborted) {
              runViewTransition(() => removeUpload(entry.id));
              return;
            }
            const msg = humanError(err, "Upload failed.");
            setUploads((prev) => prev.map((u) => (u.id === entry.id ? { ...u, status: "error", error: msg } : u)));
          }
        })();
      }
    },
    [ttlChoice, config?.chunkSizeBytes, config?.maxFileUploadBytes, filesCol, removeUpload],
  );

  // Paste images/videos/files directly from clipboard anywhere on the page.
  useEffect(() => {
    function onPaste(e: ClipboardEvent) {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable)) {
        return;
      }
      const items = Array.from(e.clipboardData?.files ?? []);
      if (items.length === 0) return;
      e.preventDefault();
      const named = items.map((f, idx) => {
        if (f.name && f.name !== "image.png") return f;
        const ext = f.type.split("/")[1]?.replace(/[^a-z0-9]/gi, "") || "bin";
        const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
        const name = items.length > 1 ? `paste-${stamp}-${idx + 1}.${ext}` : `paste-${stamp}.${ext}`;
        return new File([f], name, { type: f.type });
      });
      startUploads(named);
    }
    window.addEventListener("paste", onPaste);
    return () => window.removeEventListener("paste", onPaste);
  }, [startUploads]);

  function onDragEnter(e: DragEvent) {
    e.preventDefault();
    dragDepthRef.current++;
    if (!dragging) {
      runViewTransition(() => setDragging(true));
    }
  }

  function onDragOver(e: DragEvent) {
    e.preventDefault();
  }

  function onDragLeave(e: DragEvent) {
    e.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      runViewTransition(() => setDragging(false));
    }
  }

  function onDrop(e: DragEvent) {
    e.preventDefault();
    dragDepthRef.current = 0;
    setDragging(false);
    const dropped = Array.from(e.dataTransfer.files ?? []);
    startUploads(dropped);
  }

  const allFiles = useMemo(
    () => (filesQ.data ?? []).filter((f) => f.expiresAt === null || f.expiresAt > now),
    [filesQ.data, now],
  );

  const counts = useMemo(() => {
    let video = 0;
    let image = 0;
    let other = 0;
    for (const f of allFiles) {
      const k = mediaKind(f.contentType);
      if (k === "video") video++;
      else if (k === "image") image++;
      else other++;
    }
    return { all: allFiles.length, video, image, other };
  }, [allFiles]);

  const visibleFiles = useMemo(
    () => allFiles.filter((f) => matchesFilter(f, filter, search)),
    [allFiles, filter, search],
  );

  const activePreviewIndex = useMemo(
    () => (previewId ? visibleFiles.findIndex((f) => f.id === previewId) : -1),
    [previewId, visibleFiles],
  );
  const activePreview = activePreviewIndex >= 0 ? visibleFiles[activePreviewIndex] : null;

  const openPreview = useCallback((id: string) => {
    // Tag the source card BEFORE the view-transition snapshot so it morphs directly into the stage.
    setMorphId(id);
    requestAnimationFrame(() => {
      runViewTransition(() => {
        setPreviewId(id);
      });
    });
  }, []);

  const closePreview = useCallback(() => {
    if (!previewId) return;
    const closingId = previewId;
    setMorphId(closingId);
    runViewTransition(() => {
      setPreviewId(null);
    });
    window.setTimeout(() => {
      setMorphId((cur) => (cur === closingId ? null : cur));
    }, 450);
  }, [previewId]);

  const stepPreview = useCallback(
    (delta: number) => {
      if (activePreviewIndex < 0 || visibleFiles.length <= 1) return;
      const next = visibleFiles[(activePreviewIndex + delta + visibleFiles.length) % visibleFiles.length];
      if (!next) return;
      setMorphId(next.id);
      runViewTransition(() => {
        setPreviewId(next.id);
      });
    },
    [activePreviewIndex, visibleFiles],
  );

  const handleFilterChange = useCallback(
    (next: MediaFilter) => {
      if (next === filter) return;
      runViewTransition(() => {
        setFilter(next);
      });
    },
    [filter],
  );

  const handleDelete = useCallback(
    (id: string) => {
      if (previewId === id) {
        setPreviewId(null);
        setMorphId(null);
      }
      runViewTransition(() => {
        toastOnFailure(filesCol.delete(id), "Could not delete file.");
      });
    },
    [filesCol, previewId],
  );

  const usedBytes = usageQ.data?.storageBytes ?? 0;
  const limitBytes = quotaQ.data?.limits.storageBytes ?? 0;
  const pct = limitBytes > 0 ? percentUsed(usedBytes, limitBytes) : 0;
  const hasItems = allFiles.length > 0 || uploads.length > 0;
  const compactDropzone = hasItems && !dragging;

  return (
    <>
      <div
        inert={Boolean(activePreview) || undefined}
        className="flex flex-col gap-6"
        onDragEnter={onDragEnter}
        onDragOver={onDragOver}
        onDragLeave={onDragLeave}
        onDrop={onDrop}
      >
        {/* Clean header with live storage meter — no duplicate upload button */}
        <header className="flex flex-wrap items-end justify-between gap-4">
          <div className="space-y-1">
            <div className="flex items-center gap-2.5">
              <h1 className="text-2xl font-semibold tracking-tight">Files</h1>
              {allFiles.length > 0 ? (
                <Badge variant="secondary" className="rounded-full px-2.5 font-mono text-xs tabular-nums">
                  {allFiles.length}
                </Badge>
              ) : null}
            </div>
            <p className="text-sm text-muted-foreground">Drop, pick, or paste media for instant shareable links.</p>
          </div>

          {limitBytes > 0 ? (
            <div className="flex items-center gap-3 rounded-full border bg-card/80 px-3.5 py-1.5 text-xs text-muted-foreground">
              <span className="tabular-nums">
                <strong className="font-medium text-foreground">{formatBytes(usedBytes)}</strong> /{" "}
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

        {/* Hidden multi-file picker */}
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

        {/* Adaptive Playful Dropzone: expands on empty/drag, compacts neatly once files live below */}
        <div
          data-dragging={dragging ? "true" : "false"}
          style={{ viewTransitionName: "upload-dock" }}
          className={cn(
            "dropzone-surface relative overflow-hidden rounded-2xl border border-dashed transition-[border-color,padding,transform,box-shadow] duration-[var(--dur-base)] ease-[var(--ease)]",
            dragging
              ? "scale-[1.008] border-primary py-12"
              : compactDropzone
                ? "border-border/90 px-5 py-4 hover:border-primary/45"
                : "border-border/90 px-6 py-12 hover:border-primary/45",
          )}
        >
          {compactDropzone ? (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-3">
                <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-primary/15 text-primary">
                  <Upload className="size-4" aria-hidden="true" />
                </span>
                <div className="min-w-0">
                  <p className="text-sm font-medium">Drop files anywhere or paste from clipboard</p>
                  <p className="text-xs text-muted-foreground">
                    Auto-chunks large videos
                    {config?.maxFileUploadBytes ? ` up to ${formatBytes(config.maxFileUploadBytes)}` : ""}.
                  </p>
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <ExpirySelect
                  value={ttlChoice}
                  onChange={setTtlChoice}
                  defaultLabel={effectiveDefaultLabel}
                  options={ttlOptions}
                />
                <Button
                  type="button"
                  size="sm"
                  onClick={() => fileInputRef.current?.click()}
                  className="rounded-full px-4 font-semibold"
                >
                  <Upload />
                  Choose files
                </Button>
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
                <Button
                  type="button"
                  size="lg"
                  onClick={() => fileInputRef.current?.click()}
                  className="rounded-full px-6 font-semibold shadow-sm"
                >
                  <Upload />
                  Choose files
                </Button>
                <ExpirySelect
                  value={ttlChoice}
                  onChange={setTtlChoice}
                  defaultLabel={effectiveDefaultLabel}
                  options={ttlOptions}
                />
              </div>
            </div>
          )}
        </div>

        {/* Filter Pills (with gliding active pill) + Search */}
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
                    onClick={() => handleFilterChange(key)}
                    aria-pressed={active}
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
              <Input
                type="search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search files…"
                aria-label="Search files"
                className="rounded-full bg-card/80 pl-9"
              />
            </div>
          </div>
        ) : null}

        {/* Unified Live Media Grid (in-flight uploads sit seamlessly in the same grid!) */}
        {filesQ.isLoadingError ? (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertDescription>Files could not be loaded. Refresh to retry.</AlertDescription>
          </Alert>
        ) : !filesQ.isReady ? (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3" aria-busy="true" aria-label="Loading files">
            {[0, 1, 2].map((i) => (
              <Skeleton key={i} className="h-64 rounded-2xl" />
            ))}
          </div>
        ) : !hasItems ? (
          <Empty className="min-h-40 rounded-2xl border border-dashed bg-card/30">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <Film />
              </EmptyMedia>
              <EmptyTitle>Your hoard is empty</EmptyTitle>
              <EmptyDescription>
                Every file you drop above appears right here with instant preview and a copyable link.
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : visibleFiles.length === 0 && uploads.length === 0 ? (
          <Empty className="min-h-40 rounded-2xl border border-dashed bg-card/30">
            <EmptyHeader>
              <EmptyTitle>No matching files</EmptyTitle>
              <EmptyDescription>Try switching filters or clearing your search.</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {uploads.map((u) => (
              <UploadingCard
                key={u.id}
                upload={u}
                onCancel={() => {
                  if (u.status === "uploading") u.controller.abort();
                  else runViewTransition(() => removeUpload(u.id));
                }}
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
                onPreview={() => openPreview(file.id)}
                onDelete={() => handleDelete(file.id)}
              />
            ))}
          </div>
        )}

        {/* Cinema Full-Stage Preview with Shared-Element Morph */}
      </div>
      {activePreview
        ? createPortal(
            <CinemaPreviewStage
              file={activePreview}
              index={activePreviewIndex}
              total={visibleFiles.length}
              ttlOptions={ttlOptions}
              onClose={closePreview}
              onPrev={() => stepPreview(-1)}
              onNext={() => stepPreview(1)}
              onDelete={() => handleDelete(activePreview.id)}
            />,
            document.body,
          )
        : null}
    </>
  );
}

function ExpirySelect({
  value,
  onChange,
  defaultLabel,
  options,
}: {
  value: string;
  onChange: (next: string) => void;
  defaultLabel: string;
  options: ReturnType<typeof allowedTtlOptions>;
}) {
  return (
    <div className="flex items-center gap-1.5 rounded-full border bg-card/90 pl-3 pr-1 py-0.5">
      <Clock className="size-3.5 text-primary" aria-hidden="true" />
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger
          size="sm"
          aria-label="File expiry"
          className="h-7 border-0 bg-transparent px-1.5 shadow-none focus-visible:ring-0"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={DEFAULT_TTL_SENTINEL}>Default ({defaultLabel})</SelectItem>
          {options.map((opt) => (
            <SelectItem key={opt.value} value={opt.value}>
              {opt.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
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
        u.status === "error" ? "border-destructive/60" : "border-primary/45",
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
          {u.status === "error" ? (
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
          <div className="text-xs text-muted-foreground">{u.status === "error" ? "Upload failed" : "Uploading…"}</div>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={u.status === "error" ? `Dismiss ${u.filename}` : `Cancel ${u.filename}`}
          onClick={onCancel}
        >
          <X className="size-4" />
        </Button>
      </div>
    </article>
  );
}

function FileCard({
  file,
  isFresh,
  isMorphTarget,
  isHiddenBehindStage,
  ttlOptions,
  onPreview,
  onDelete,
}: {
  file: FileItem;
  isFresh: boolean;
  isMorphTarget: boolean;
  isHiddenBehindStage: boolean;
  ttlOptions: ReturnType<typeof allowedTtlOptions>;
  onPreview: () => void;
  onDelete: () => void;
}) {
  const kind = mediaKind(file.contentType);
  const ext = fileExtension(file.filename);
  const { files: filesCol } = useLive();

  const updateExpiry = useMutation({
    mutationFn: async (ttl: string) => {
      const res = await hoard.files.update(file.id, { ttl });
      await filesCol.utils.awaitTxId(res.txid);
      return res;
    },
    onSuccess: () => toast.success("Expiry updated."),
    onError: (err) => toast.error(humanError(err, "Could not update expiry.")),
  });

  const cardStyle: CSSProperties = isMorphTarget ? {} : { viewTransitionName: `file-card-${file.id}` };

  const mediaStyle: CSSProperties = isMorphTarget ? { viewTransitionName: "active-file-media" } : {};

  return (
    <article
      style={cardStyle}
      className={cn(
        "group flex flex-col overflow-hidden rounded-2xl border bg-card transition-[border-color,box-shadow,transform] duration-[var(--dur-fast)] ease-[var(--ease)] hover:-translate-y-0.5 hover:border-primary/40",
        isFresh && "animate-success-pop border-success/60 ring-2 ring-success/25",
        isHiddenBehindStage && "opacity-0",
      )}
    >
      <button
        type="button"
        onClick={onPreview}
        aria-label={`Preview ${file.filename}`}
        style={mediaStyle}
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
          <>
            <video src={file.url} preload="metadata" muted playsInline className="size-full object-cover" />
            <span className="absolute flex size-12 items-center justify-center rounded-full border border-primary/40 bg-background/85 text-primary shadow-md backdrop-blur-xs transition-transform duration-[var(--dur-fast)] ease-[var(--ease)] group-hover:scale-110">
              <Play className="size-5 translate-x-0.5 fill-current" aria-hidden="true" />
            </span>
          </>
        ) : (
          <div className="flex flex-col items-center gap-2">
            {kind === "audio" ? (
              <FileAudio className="size-8 text-primary/85" aria-hidden="true" />
            ) : file.contentType.startsWith("text/") || file.contentType === "application/pdf" ? (
              <FileText className="size-8 text-primary/85" aria-hidden="true" />
            ) : (
              <FileIcon className="size-8 text-primary/85" aria-hidden="true" />
            )}
            <Badge variant="secondary" className="rounded-full font-mono text-[11px]">
              {ext}
            </Badge>
          </div>
        )}

        {/* Corner media type + fresh badge */}
        <div className="pointer-events-none absolute top-2.5 left-2.5 flex items-center gap-1.5">
          {kind === "video" ? (
            <span className="rounded-full bg-background/80 px-2 py-0.5 font-mono text-[10px] font-medium uppercase tracking-wider text-foreground backdrop-blur-xs">
              Video
            </span>
          ) : kind === "image" ? (
            <span className="rounded-full bg-background/80 px-2 py-0.5 font-mono text-[10px] font-medium uppercase tracking-wider text-foreground backdrop-blur-xs">
              Photo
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
              onClick={onPreview}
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
            <Select value="" disabled={updateExpiry.isPending} onValueChange={(ttl) => updateExpiry.mutate(ttl)}>
              <SelectTrigger
                size="sm"
                aria-label={`Expiry for ${file.filename}: ${expiryLabel(file.expiresAt)}`}
                className="h-5 gap-1 border-0 bg-transparent p-0 text-xs text-muted-foreground shadow-none hover:text-primary focus-visible:ring-0"
              >
                <span className={file.expiresAt === null ? "text-primary/90" : undefined}>
                  {expiryLabel(file.expiresAt)}
                </span>
              </SelectTrigger>
              <SelectContent>
                {ttlOptions.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    Set: {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className="mt-auto flex items-center gap-1.5">
          <CopyButton text={file.url} label="Copy link" className="flex-1 rounded-full" />
          <Button asChild variant="outline" size="icon-sm" className="rounded-full" title="Open in new tab">
            <a href={file.url} target="_blank" rel="noreferrer" aria-label={`Open ${file.filename} in new tab`}>
              <ExternalLink className="size-3.5" />
            </a>
          </Button>
          <InlineDeleteButton filename={file.filename} onConfirm={onDelete} />
        </div>
      </div>
    </article>
  );
}

/**
 * Two-step inline delete pill: morphs in-place right under the user's cursor
 * instead of popping a disconnected full-screen confirmation modal.
 */
function InlineDeleteButton({ filename, onConfirm }: { filename: string; onConfirm: () => void }) {
  const [armed, setArmed] = useState(false);

  useEffect(() => {
    if (!armed) return;
    const id = window.setTimeout(() => setArmed(false), 4000);
    return () => window.clearTimeout(id);
  }, [armed]);

  if (armed) {
    return (
      <div className="inline-flex items-center gap-1 rounded-full border border-destructive/50 bg-destructive/15 p-0.5 pl-2">
        <button
          type="button"
          onClick={() => {
            setArmed(false);
            onConfirm();
          }}
          className="inline-flex items-center gap-1 text-xs font-medium text-destructive hover:underline"
          aria-label={`Confirm delete ${filename}`}
        >
          <Check className="size-3" />
          Delete
        </button>
        <button
          type="button"
          onClick={() => setArmed(false)}
          aria-label="Cancel delete"
          className="inline-flex size-6 items-center justify-center rounded-full text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          <X className="size-3" />
        </button>
      </div>
    );
  }

  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-sm"
      className="rounded-full text-muted-foreground hover:bg-destructive/15 hover:text-destructive"
      aria-label={`Delete ${filename}`}
      title="Delete file"
      onClick={() => setArmed(true)}
    >
      <Trash2 className="size-3.5" />
    </Button>
  );
}

/**
 * Cinema-black preview stage with shared-element View Transition morphing from
 * the clicked card's media surface straight to center stage and back, plus
 * keyboard arrow gliding between files.
 */
function CinemaPreviewStage({
  file,
  index,
  total,
  ttlOptions,
  onClose,
  onPrev,
  onNext,
  onDelete,
}: {
  file: FileItem;
  index: number;
  total: number;
  ttlOptions: ReturnType<typeof allowedTtlOptions>;
  onClose: () => void;
  onPrev: () => void;
  onNext: () => void;
  onDelete: () => void;
}) {
  const { files: filesCol } = useLive();
  const updateExpiry = useMutation({
    mutationFn: async (ttl: string) => {
      const res = await hoard.files.update(file.id, { ttl });
      await filesCol.utils.awaitTxId(res.txid);
      return res;
    },
    onSuccess: () => toast.success("Expiry updated."),
    onError: (err) => toast.error(humanError(err, "Could not update expiry.")),
  });

  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") onClose();
      else if (e.key === "ArrowLeft") onPrev();
      else if (e.key === "ArrowRight") onNext();
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onClose, onPrev, onNext]);

  const kind = mediaKind(file.contentType);
  const downloadUrl = `${file.url}${file.url.includes("?") ? "&" : "?"}download=1`;

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={file.filename}
      style={{ viewTransitionName: "preview-backdrop" }}
      className="fixed inset-0 z-50 flex flex-col items-center justify-between bg-background/92 p-4 backdrop-blur-md sm:p-6"
    >
      {/* Clickable backdrop area */}
      <div aria-hidden="true" onClick={onClose} className="absolute inset-0 cursor-default bg-transparent" />

      {/* Top bar */}
      <div className="relative z-10 flex w-full max-w-5xl items-center justify-between gap-4">
        <div className="min-w-0">
          <h2 className="truncate text-base font-semibold tracking-tight">{file.filename}</h2>
          <p className="text-xs text-muted-foreground tabular-nums">
            {formatBytes(file.size)} · {file.contentType} · {expiryLabel(file.expiresAt)}
            {total > 1 ? ` · ${index + 1} / ${total}` : ""}
          </p>
        </div>
        <Button
          type="button"
          variant="outline"
          size="icon-sm"
          aria-label="Close"
          className="rounded-full bg-card/90"
          onClick={onClose}
        >
          <X className="size-4" />
        </Button>
      </div>

      {/* Center media stage (shared element morph target!) */}
      <div className="relative z-10 my-4 flex min-h-0 w-full max-w-5xl flex-1 items-center justify-center gap-3">
        {total > 1 ? (
          <Button
            type="button"
            variant="outline"
            size="icon"
            aria-label="Previous file"
            onClick={onPrev}
            className="hidden shrink-0 rounded-full bg-card/85 sm:inline-flex"
          >
            <ChevronLeft className="size-5" />
          </Button>
        ) : null}

        <div
          style={{ viewTransitionName: "active-file-media" }}
          className="flex max-h-[68vh] w-full max-w-4xl items-center justify-center overflow-hidden rounded-2xl border border-border/80 bg-card shadow-2xl"
        >
          {kind === "image" ? (
            <img src={file.url} alt={file.filename} className="max-h-[68vh] w-auto object-contain" />
          ) : kind === "video" ? (
            <video src={file.url} controls playsInline className="max-h-[68vh] w-full bg-background">
              <track kind="captions" />
            </video>
          ) : kind === "audio" ? (
            <div className="flex w-full flex-col items-center gap-4 p-12">
              <FileAudio className="size-12 text-primary" aria-hidden="true" />
              <audio src={file.url} controls className="w-full max-w-md">
                <track kind="captions" />
              </audio>
            </div>
          ) : (
            <div className="flex flex-col items-center gap-3 p-14 text-center text-muted-foreground">
              {file.contentType.startsWith("image/") ? (
                <ImageIcon className="size-12 text-primary" aria-hidden="true" />
              ) : (
                <FileIcon className="size-12 text-primary" aria-hidden="true" />
              )}
              <p className="text-sm">Open or download to view this file.</p>
            </div>
          )}
        </div>

        {total > 1 ? (
          <Button
            type="button"
            variant="outline"
            size="icon"
            aria-label="Next file"
            onClick={onNext}
            className="hidden shrink-0 rounded-full bg-card/85 sm:inline-flex"
          >
            <ChevronRight className="size-5" />
          </Button>
        ) : null}
      </div>

      {/* Floating bottom action dock */}
      <div className="relative z-10 flex w-full max-w-3xl flex-wrap items-center justify-between gap-2 rounded-2xl border bg-card/95 p-2.5 shadow-xl backdrop-blur-md">
        <div className="flex flex-wrap items-center gap-1.5">
          <CopyButton text={file.url} label="Copy link" variant="default" className="rounded-full font-semibold" />
          <Button asChild variant="outline" size="sm" className="rounded-full">
            <a href={file.url} target="_blank" rel="noreferrer">
              <ExternalLink />
              Open
            </a>
          </Button>
          <Button asChild variant="outline" size="sm" className="rounded-full">
            <a href={downloadUrl}>
              <Download />
              Download
            </a>
          </Button>
        </div>

        <div className="flex items-center gap-2">
          <Select value="" disabled={updateExpiry.isPending} onValueChange={(ttl) => updateExpiry.mutate(ttl)}>
            <SelectTrigger size="sm" className="h-8 w-36 rounded-full" aria-label="Change expiry">
              <SelectValue placeholder="Change expiry" />
            </SelectTrigger>
            <SelectContent>
              {ttlOptions.map((opt) => (
                <SelectItem key={opt.value} value={opt.value}>
                  {opt.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <InlineDeleteButton filename={file.filename} onConfirm={onDelete} />
        </div>
      </div>
    </div>
  );
}
