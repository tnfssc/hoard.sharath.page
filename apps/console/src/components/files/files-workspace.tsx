import type { FileItem, UploadProgress } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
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
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@hoard/ui/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Input } from "@hoard/ui/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@hoard/ui/components/ui/select";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { formatBytes, percentUsed, relativeTime } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { cn } from "@hoard/ui/lib/utils";
import { useLiveQuery } from "@tanstack/react-db";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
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
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent } from "react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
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
  const [filter, setFilter] = useState<MediaFilter>("all");
  const [search, setSearch] = useState("");
  const [preview, setPreview] = useState<FileItem | null>(null);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 60_000);
    return () => window.clearInterval(id);
  }, []);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const dragDepthRef = useRef(0);

  const ttlOptions = useMemo(() => allowedTtlOptions(config), [config]);
  const effectiveDefaultTtl = org?.defaultFileTtl || config?.defaultFileTtl || "3d";
  const effectiveDefaultLabel = formatTtlLabel(effectiveDefaultTtl);

  const startUploads = useCallback(
    (incoming: File[]) => {
      if (incoming.length === 0) return;
      const ttl = ttlChoice === DEFAULT_TTL_SENTINEL ? undefined : ttlChoice;
      const chunkSizeBytes = config?.chunkSizeBytes ?? 50 * 1024 * 1024;
      const maxBytes = config?.maxFileUploadBytes ?? 5 * 1024 * 1024 * 1024;

      for (const file of incoming) {
        const localId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
        const controller = new AbortController();

        if (file.size > maxBytes) {
          toast.error(`${file.name} exceeds the ${formatBytes(maxBytes)} upload limit.`);
          continue;
        }

        const entry: ActiveUpload = {
          id: localId,
          filename: file.name || "pasted-file",
          size: file.size,
          loaded: 0,
          status: "uploading",
          controller,
        };
        setUploads((prev) => [entry, ...prev]);

        void (async () => {
          try {
            const res = await hoard.files.upload(file, {
              ttl,
              chunkSizeBytes,
              signal: controller.signal,
              onProgress: (p: UploadProgress) => {
                setUploads((prev) =>
                  prev.map((u) =>
                    u.id === localId
                      ? { ...u, loaded: p.loaded, chunkIndex: p.chunkIndex, totalChunks: p.totalChunks }
                      : u,
                  ),
                );
              },
            });
            await filesCol.utils.awaitTxId(res.txid);
            setUploads((prev) => prev.filter((u) => u.id !== localId));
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
            if (controller.signal.aborted) {
              setUploads((prev) => prev.filter((u) => u.id !== localId));
              return;
            }
            const msg = humanError(err, "Upload failed.");
            setUploads((prev) => prev.map((u) => (u.id === localId ? { ...u, status: "error", error: msg } : u)));
          }
        })();
      }
    },
    [ttlChoice, config?.chunkSizeBytes, config?.maxFileUploadBytes, filesCol],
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
    setDragging(true);
  }

  function onDragOver(e: DragEvent) {
    e.preventDefault();
  }

  function onDragLeave(e: DragEvent) {
    e.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) setDragging(false);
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

  const visibleFiles = useMemo(
    () => allFiles.filter((f) => matchesFilter(f, filter, search)),
    [allFiles, filter, search],
  );

  // Keep preview modal in sync with live updates (e.g. expiry change or deletion).
  const activePreview = useMemo(
    () => (preview ? (allFiles.find((f) => f.id === preview.id) ?? null) : null),
    [preview, allFiles],
  );

  const usedBytes = usageQ.data?.storageBytes ?? 0;
  const limitBytes = quotaQ.data?.limits.storageBytes ?? 0;
  const pct = limitBytes > 0 ? percentUsed(usedBytes, limitBytes) : 0;

  return (
    <div
      className="flex flex-col gap-6"
      onDragEnter={onDragEnter}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
    >
      <PageHeader
        title="Files"
        description={
          limitBytes > 0 ? (
            <span className="inline-flex flex-wrap items-center gap-2">
              <span>
                {formatBytes(usedBytes)} of {formatBytes(limitBytes)} used
              </span>
              <span
                className="inline-block h-1.5 w-20 overflow-hidden rounded-full bg-muted align-middle"
                aria-hidden="true"
              >
                <span
                  className={cn("block h-full", pct >= 90 ? "bg-destructive" : "bg-primary")}
                  style={{ width: `${pct}%`, transition: "width var(--dur-base) var(--ease)" }}
                />
              </span>
            </span>
          ) : (
            "Drop a video, photo, or file to get a shareable link."
          )
        }
        actions={
          <Button size="sm" onClick={() => fileInputRef.current?.click()}>
            <Upload />
            Upload
          </Button>
        }
      />

      {/* Hidden multi-file picker shared by header button and dropzone */}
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

      {/* Primary Dropzone */}
      <div
        className={cn(
          "flex flex-col items-center gap-4 rounded-xl border border-dashed px-6 py-10 text-center transition-[border-color,background-color] duration-[var(--dur-fast)] ease-[var(--ease)]",
          dragging ? "border-primary bg-accent" : "bg-card/40 hover:border-foreground/30",
        )}
      >
        <div className="flex size-12 items-center justify-center rounded-full bg-muted text-muted-foreground">
          <Upload className="size-5" aria-hidden="true" />
        </div>
        <div className="space-y-1">
          <p className="text-base font-medium">{dragging ? "Drop to upload" : "Drop videos, photos, or files here"}</p>
          <p className="text-sm text-muted-foreground">
            Or paste from clipboard. Large videos upload in chunks automatically
            {config?.maxFileUploadBytes ? ` (up to ${formatBytes(config.maxFileUploadBytes)})` : ""}.
          </p>
        </div>
        <div className="flex flex-wrap items-center justify-center gap-2">
          <Button type="button" onClick={() => fileInputRef.current?.click()}>
            <Upload />
            Choose files
          </Button>
          <div className="flex items-center gap-1.5">
            <Clock className="size-4 text-muted-foreground" aria-hidden="true" />
            <Select value={ttlChoice} onValueChange={setTtlChoice}>
              <SelectTrigger size="sm" aria-label="File expiry" className="min-w-40">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={DEFAULT_TTL_SENTINEL}>Default ({effectiveDefaultLabel})</SelectItem>
                {ttlOptions.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
      </div>

      {/* Active Upload Queue */}
      {uploads.length > 0 ? (
        <div className="space-y-2" aria-live="polite" aria-label="Active uploads">
          {uploads.map((u) => {
            const percent = u.size > 0 ? Math.min(100, Math.round((u.loaded / u.size) * 100)) : 100;
            return (
              <div key={u.id} className="rounded-lg border bg-card p-3">
                <div className="flex items-center justify-between gap-3">
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-sm font-medium">{u.filename}</div>
                    <div className="text-xs text-muted-foreground tabular-nums">
                      {u.status === "error" ? (
                        <span className="inline-flex items-center gap-1 text-destructive">
                          <CircleAlert className="size-3.5 shrink-0" aria-hidden="true" />
                          {u.error}
                        </span>
                      ) : (
                        <>
                          {formatBytes(u.loaded)} / {formatBytes(u.size)} ({percent}%)
                          {u.totalChunks && u.totalChunks > 1
                            ? ` · chunk ${Math.min((u.chunkIndex ?? 0) + 1, u.totalChunks)}/${u.totalChunks}`
                            : ""}
                        </>
                      )}
                    </div>
                  </div>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={u.status === "error" ? `Dismiss ${u.filename}` : `Cancel ${u.filename}`}
                    onClick={() => {
                      if (u.status === "uploading") u.controller.abort();
                      else setUploads((prev) => prev.filter((item) => item.id !== u.id));
                    }}
                  >
                    <X className="size-4" />
                  </Button>
                </div>
                {u.status === "uploading" ? (
                  <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-muted">
                    <div
                      className="h-full bg-primary"
                      style={{ width: `${percent}%`, transition: "width var(--dur-fast) var(--ease)" }}
                    />
                  </div>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}

      {/* Search & Filter */}
      {allFiles.length > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="relative min-w-52 flex-1 sm:max-w-xs">
            <Search
              className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
              aria-hidden="true"
            />
            <Input
              type="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search files…"
              aria-label="Search files"
              className="pl-8"
            />
          </div>
          <div className="flex flex-wrap items-center gap-1" role="group" aria-label="Filter by type">
            {(
              [
                ["all", "All"],
                ["video", "Videos"],
                ["image", "Images"],
                ["other", "Other"],
              ] as const
            ).map(([key, label]) => (
              <Button
                key={key}
                type="button"
                size="sm"
                variant={filter === key ? "secondary" : "ghost"}
                onClick={() => setFilter(key)}
              >
                {label}
              </Button>
            ))}
          </div>
        </div>
      ) : null}

      {/* Live Files Grid */}
      {filesQ.isLoadingError ? (
        <Alert variant="destructive">
          <CircleAlert />
          <AlertDescription>Files could not be loaded. Refresh to retry.</AlertDescription>
        </Alert>
      ) : !filesQ.isReady ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3" aria-busy="true" aria-label="Loading files">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-60 rounded-xl" />
          ))}
        </div>
      ) : allFiles.length === 0 ? (
        <Empty className="min-h-48 border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <Film />
            </EmptyMedia>
            <EmptyTitle>No files yet</EmptyTitle>
            <EmptyDescription>
              Drop a video, screenshot, or any file above to get an instant public link.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : visibleFiles.length === 0 ? (
        <Empty className="min-h-40 border border-dashed">
          <EmptyHeader>
            <EmptyTitle>No matching files</EmptyTitle>
            <EmptyDescription>Try a different search or filter.</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {visibleFiles.map((file) => (
            <FileCard
              key={file.id}
              file={file}
              onPreview={() => setPreview(file)}
              onDelete={() => {
                toastOnFailure(filesCol.delete(file.id), "Could not delete file.");
              }}
            />
          ))}
        </div>
      )}

      {/* Preview & Details Modal */}
      <FilePreviewDialog
        file={activePreview}
        ttlOptions={ttlOptions}
        onClose={() => setPreview(null)}
        onDelete={(id) => {
          setPreview(null);
          toastOnFailure(filesCol.delete(id), "Could not delete file.");
        }}
      />
    </div>
  );
}

function FileCard({ file, onPreview, onDelete }: { file: FileItem; onPreview: () => void; onDelete: () => void }) {
  const kind = mediaKind(file.contentType);
  const ext = fileExtension(file.filename);

  return (
    <article className="group flex flex-col overflow-hidden rounded-xl border bg-card transition-[border-color] duration-[var(--dur-fast)] ease-[var(--ease)] hover:border-foreground/25">
      <button
        type="button"
        onClick={onPreview}
        aria-label={`Preview ${file.filename}`}
        className="relative flex aspect-video w-full items-center justify-center overflow-hidden bg-muted text-muted-foreground outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        {kind === "image" ? (
          <img
            src={file.url}
            alt={file.filename}
            loading="lazy"
            className="size-full object-cover transition-transform duration-[var(--dur-base)] ease-[var(--ease)] group-hover:scale-[1.02]"
          />
        ) : kind === "video" ? (
          <>
            <video src={file.url} preload="metadata" muted playsInline className="size-full object-cover" />
            <span className="absolute flex size-10 items-center justify-center rounded-full bg-background/85 text-foreground shadow-sm backdrop-blur-xs">
              <Play className="size-4 translate-x-0.5 fill-current" aria-hidden="true" />
            </span>
          </>
        ) : (
          <div className="flex flex-col items-center gap-2">
            {kind === "audio" ? (
              <FileAudio className="size-8" aria-hidden="true" />
            ) : file.contentType.startsWith("text/") || file.contentType === "application/pdf" ? (
              <FileText className="size-8" aria-hidden="true" />
            ) : (
              <FileIcon className="size-8" aria-hidden="true" />
            )}
            <Badge variant="secondary" className="font-mono text-[11px]">
              {ext}
            </Badge>
          </div>
        )}
      </button>

      <div className="flex flex-1 flex-col gap-3 p-3.5">
        <div className="min-w-0 space-y-1">
          <div className="flex items-start justify-between gap-2">
            <button
              type="button"
              onClick={onPreview}
              title={file.filename}
              className="truncate text-left text-sm font-medium underline-offset-4 hover:underline"
            >
              {file.filename}
            </button>
            <Badge variant="outline" className="shrink-0 text-[11px] font-normal text-muted-foreground">
              {formatBytes(file.size)}
            </Badge>
          </div>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground">
            <span>{relativeTime(file.createdAt)}</span>
            <span aria-hidden="true">·</span>
            <span>{expiryLabel(file.expiresAt)}</span>
          </div>
        </div>

        <div className="mt-auto flex items-center gap-1.5">
          <CopyButton text={file.url} label="Copy link" className="flex-1" />
          <Button asChild variant="outline" size="icon-sm" title="Open in new tab">
            <a href={file.url} target="_blank" rel="noreferrer" aria-label={`Open ${file.filename} in new tab`}>
              <ExternalLink className="size-3.5" />
            </a>
          </Button>
          <DeleteFileButton filename={file.filename} onConfirm={onDelete} />
        </div>
      </div>
    </article>
  );
}

function DeleteFileButton({ filename, onConfirm }: { filename: string; onConfirm: () => void }) {
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={`Delete ${filename}`} title="Delete file">
          <Trash2 className="size-3.5 text-muted-foreground hover:text-destructive" />
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete file?</AlertDialogTitle>
          <AlertDialogDescription>
            <span className="font-medium text-foreground">{filename}</span> will be permanently deleted and its public
            link will stop working immediately.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction onClick={onConfirm}>Delete</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

function FilePreviewDialog({
  file,
  ttlOptions,
  onClose,
  onDelete,
}: {
  file: FileItem | null;
  ttlOptions: ReturnType<typeof allowedTtlOptions>;
  onClose: () => void;
  onDelete: (id: string) => void;
}) {
  const { files: filesCol } = useLive();
  const updateExpiry = useMutation({
    mutationFn: async ({ id, ttl }: { id: string; ttl: string }) => {
      const res = await hoard.files.update(id, { ttl });
      await filesCol.utils.awaitTxId(res.txid);
      return res;
    },
    onSuccess: () => toast.success("Expiry updated."),
    onError: (err) => toast.error(humanError(err, "Could not update expiry.")),
  });

  if (!file) return null;
  const kind = mediaKind(file.contentType);
  const downloadUrl = `${file.url}${file.url.includes("?") ? "&" : "?"}download=1`;

  return (
    <Dialog open={Boolean(file)} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle className="truncate pr-6">{file.filename}</DialogTitle>
          <DialogDescription>
            {formatBytes(file.size)} · {file.contentType} · {expiryLabel(file.expiresAt)}
          </DialogDescription>
        </DialogHeader>

        <div className="flex max-h-[60vh] items-center justify-center overflow-hidden rounded-lg border bg-muted">
          {kind === "image" ? (
            <img src={file.url} alt={file.filename} className="max-h-[60vh] w-auto object-contain" />
          ) : kind === "video" ? (
            <video src={file.url} controls playsInline className="max-h-[60vh] w-full bg-background">
              <track kind="captions" />
            </video>
          ) : kind === "audio" ? (
            <div className="flex w-full flex-col items-center gap-4 p-8">
              <FileAudio className="size-10 text-muted-foreground" aria-hidden="true" />
              <audio src={file.url} controls className="w-full max-w-md">
                <track kind="captions" />
              </audio>
            </div>
          ) : (
            <div className="flex flex-col items-center gap-3 p-10 text-center text-muted-foreground">
              {file.contentType.startsWith("image/") ? (
                <ImageIcon className="size-10" aria-hidden="true" />
              ) : (
                <FileIcon className="size-10" aria-hidden="true" />
              )}
              <p className="text-sm">Open or download to view this file.</p>
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
          <div className="flex flex-wrap items-center gap-2">
            <CopyButton text={file.url} label="Copy link" />
            <Button asChild variant="outline" size="sm">
              <a href={file.url} target="_blank" rel="noreferrer">
                <ExternalLink />
                Open
              </a>
            </Button>
            <Button asChild variant="outline" size="sm">
              <a href={downloadUrl}>
                <Download />
                Download
              </a>
            </Button>
          </div>
          <div className="flex items-center gap-2">
            <Select
              value=""
              disabled={updateExpiry.isPending}
              onValueChange={(ttl) => updateExpiry.mutate({ id: file.id, ttl })}
            >
              <SelectTrigger size="sm" className="w-36" aria-label="Change expiry">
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
            <DeleteFileButton filename={file.filename} onConfirm={() => onDelete(file.id)} />
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
