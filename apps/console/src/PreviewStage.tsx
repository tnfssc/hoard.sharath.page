import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Database,
  Download,
  ExternalLink,
  FileArchive,
  FileAudio,
  FileCode,
  FileIcon,
  FileJson,
  FileSpreadsheet,
  FileText,
  FileType,
  HardDrive,
  Loader2,
  Package,
  Trash2,
  X,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";

import type { FileItem } from "./api";
import { BTN_ICON_GHOST, BTN_ICON_OUTLINE, BTN_OUTLINE, CopyButton, InlineConfirm } from "./ui";
import { cn, expiryLabel, formatBytes, mediaKind, type TtlOption } from "./util";

export function FileExpirySelect({
  file,
  options,
  variant,
  onChange,
}: {
  file: FileItem;
  options: TtlOption[];
  variant: "inline" | "pill";
  onChange: (ttl: string) => void;
}) {
  return (
    <div
      className={cn(
        "relative inline-flex items-center",
        variant === "pill" && "rounded-full border bg-card/85 pr-7 pl-3",
      )}
    >
      <select
        value=""
        aria-label={
          variant === "pill" ? "Change expiry" : `Expiry for ${file.filename}: ${expiryLabel(file.expiresAt)}`
        }
        onChange={(e) => {
          if (e.target.value) onChange(e.target.value);
        }}
        className={cn(
          "cursor-pointer appearance-none bg-transparent outline-none",
          variant === "pill"
            ? "h-8 text-xs font-medium text-foreground"
            : cn(
                "pr-4 text-xs hover:text-primary",
                file.expiresAt === null ? "text-primary/90" : "text-muted-foreground",
              ),
        )}
      >
        <option value="" disabled>
          {variant === "pill" ? "Change expiry" : expiryLabel(file.expiresAt)}
        </option>
        {options.map((opt) => (
          <option key={opt.value} value={opt.value}>
            {opt.label}
          </option>
        ))}
      </select>
      <ChevronDown
        className={cn(
          "pointer-events-none absolute text-muted-foreground",
          variant === "pill" ? "right-2.5 size-3.5" : "right-0 size-3",
        )}
        aria-hidden="true"
      />
    </div>
  );
}

function AndroidMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" aria-hidden="true" className={className}>
      <path d="M4.5 16.5a7.5 7.5 0 0 1 15 0H4.5Z" stroke="currentColor" strokeWidth="1.75" strokeLinejoin="round" />
      <path d="M8.5 9.8 6.8 6.8M15.5 9.8l1.7-3" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
      <circle cx="9.25" cy="13.25" r="0.9" fill="currentColor" />
      <circle cx="14.75" cy="13.25" r="0.9" fill="currentColor" />
    </svg>
  );
}

const ARCHIVE_EXTS = new Set(["zip", "tar", "gz", "tgz", "xz", "bz2", "7z", "rar", "zst"]);
const PACKAGE_EXTS = new Set(["dmg", "pkg", "ipa", "exe", "msi", "deb", "rpm", "appimage"]);
const CODE_EXTS = new Set([
  "ts",
  "tsx",
  "js",
  "jsx",
  "mjs",
  "cjs",
  "go",
  "py",
  "rs",
  "java",
  "kt",
  "kts",
  "swift",
  "c",
  "cc",
  "cpp",
  "h",
  "hpp",
  "sh",
  "bash",
  "zsh",
  "fish",
  "html",
  "htm",
  "css",
  "scss",
  "xml",
  "yaml",
  "yml",
  "toml",
  "sql",
]);
const SHEET_EXTS = new Set(["csv", "tsv", "xls", "xlsx", "ods"]);
const DB_EXTS = new Set(["db", "sqlite", "sqlite3", "parquet"]);
const DISK_EXTS = new Set(["iso", "img", "bin", "wasm"]);
const FONT_EXTS = new Set(["ttf", "otf", "woff", "woff2"]);
const DOC_EXTS = new Set(["pdf", "md", "txt", "log", "doc", "docx", "rtf"]);

function lowerExt(filename?: string): string {
  if (!filename) return "";
  const dot = filename.lastIndexOf(".");
  return dot > 0 && dot < filename.length - 1 ? filename.slice(dot + 1).toLowerCase() : "";
}

export function FileFallbackGlyph({
  contentType,
  filename,
  className,
}: {
  contentType: string;
  filename?: string;
  className?: string;
}) {
  const kind = mediaKind(contentType);
  const ext = lowerExt(filename);
  const ct = contentType.toLowerCase();

  if (ext === "apk" || ext === "aab" || ct === "application/vnd.android.package-archive") {
    return <AndroidMark className={cn(className, "text-success")} />;
  }
  if (PACKAGE_EXTS.has(ext)) return <Package className={className} aria-hidden="true" />;
  if (ARCHIVE_EXTS.has(ext) || ct.includes("zip") || ct.includes("gzip") || ct.includes("tar")) {
    return <FileArchive className={className} aria-hidden="true" />;
  }
  if (ext === "json" || ext === "jsonl" || ct.includes("json")) {
    return <FileJson className={className} aria-hidden="true" />;
  }
  if (CODE_EXTS.has(ext)) return <FileCode className={className} aria-hidden="true" />;
  if (SHEET_EXTS.has(ext)) return <FileSpreadsheet className={className} aria-hidden="true" />;
  if (DB_EXTS.has(ext)) return <Database className={className} aria-hidden="true" />;
  if (DISK_EXTS.has(ext)) return <HardDrive className={className} aria-hidden="true" />;
  if (FONT_EXTS.has(ext)) return <FileType className={className} aria-hidden="true" />;
  if (kind === "audio") return <FileAudio className={className} aria-hidden="true" />;
  if (DOC_EXTS.has(ext) || ct.startsWith("text/") || ct === "application/pdf") {
    return <FileText className={className} aria-hidden="true" />;
  }
  return <FileIcon className={className} aria-hidden="true" />;
}

export function CinemaPreviewStage({
  file,
  poster,
  index,
  total,
  ttlOptions,
  onClose,
  onPrev,
  onNext,
  onChangeExpiry,
  onDelete,
}: {
  file: FileItem;
  poster?: string;
  index: number;
  total: number;
  ttlOptions: TtlOption[];
  onClose: () => void;
  onPrev: () => void;
  onNext: () => void;
  onChangeExpiry: (ttl: string) => void;
  onDelete: () => void;
}) {
  const kind = mediaKind(file.contentType);
  const videoRef = useRef<HTMLVideoElement>(null);
  const [videoReady, setVideoReady] = useState(false);

  useEffect(() => {
    const el = videoRef.current;
    setVideoReady(Boolean(el && el.readyState >= 2));
    return () => {
      if (!el) return;
      el.pause();
      el.removeAttribute("src");
      el.load();
    };
  }, [file.id]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
      else if (e.key === "ArrowLeft") onPrev();
      else if (e.key === "ArrowRight") onNext();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onClose, onPrev, onNext]);

  const downloadUrl = `${file.url}${file.url.includes("?") ? "&" : "?"}download=1`;

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={file.filename}
      style={{ viewTransitionName: "preview-backdrop" }}
      className="fixed inset-0 z-50 flex flex-col items-center justify-between bg-background/92 p-4 backdrop-blur-md sm:p-6"
    >
      <div aria-hidden="true" onClick={onClose} className="absolute inset-0 cursor-default bg-transparent" />

      <div className="relative z-10 flex w-full max-w-5xl items-center justify-between gap-4">
        <div className="min-w-0">
          <h2 className="truncate text-base font-semibold tracking-tight">{file.filename}</h2>
          <p className="text-xs text-muted-foreground tabular-nums">
            {formatBytes(file.size)} · {file.contentType} · {expiryLabel(file.expiresAt)}
            {total > 1 ? ` · ${index + 1} / ${total}` : ""}
          </p>
        </div>
        <button type="button" aria-label="Close" className={cn(BTN_ICON_OUTLINE, "bg-card/90")} onClick={onClose}>
          <X className="size-4" />
        </button>
      </div>

      <div className="relative z-10 my-4 flex min-h-0 w-full max-w-5xl flex-1 items-center justify-center gap-3">
        {total > 1 ? (
          <button
            type="button"
            aria-label="Previous file"
            onClick={onPrev}
            className={cn(BTN_ICON_OUTLINE, "hidden size-9 sm:inline-flex")}
          >
            <ChevronLeft className="size-5" />
          </button>
        ) : null}

        <div
          style={{ viewTransitionName: "active-file-media" }}
          className="flex max-h-[68vh] w-full max-w-4xl items-center justify-center overflow-hidden rounded-2xl border border-border/80 bg-card shadow-2xl"
        >
          {kind === "image" ? (
            <img src={file.url} alt={file.filename} className="max-h-[68vh] w-auto object-contain" />
          ) : kind === "video" ? (
            <div className="relative flex w-full items-center justify-center bg-background">
              <video
                ref={videoRef}
                key={file.id}
                src={file.url}
                poster={poster}
                controls
                autoPlay
                playsInline
                preload="auto"
                onLoadedData={() => setVideoReady(true)}
                onCanPlay={() => setVideoReady(true)}
                onError={() => setVideoReady(true)}
                className="max-h-[68vh] w-full bg-background"
              >
                <track kind="captions" />
              </video>
              {!videoReady ? (
                <div
                  aria-label="Loading video"
                  className="pointer-events-none absolute flex items-center gap-2 rounded-full border border-border/70 bg-background/80 px-3.5 py-2 text-xs text-foreground shadow-lg backdrop-blur-xs"
                >
                  <Loader2 className="size-4 animate-spin text-primary" aria-hidden="true" />
                  <span>Loading video…</span>
                </div>
              ) : null}
            </div>
          ) : kind === "audio" ? (
            <div className="flex w-full flex-col items-center gap-4 p-12">
              <FileAudio className="size-12 text-primary" aria-hidden="true" />
              <audio src={file.url} controls className="w-full max-w-md">
                <track kind="captions" />
              </audio>
            </div>
          ) : (
            <div className="flex flex-col items-center gap-3 p-14 text-center text-muted-foreground">
              <FileFallbackGlyph
                contentType={file.contentType}
                filename={file.filename}
                className="size-12 text-primary"
              />
              <p className="text-sm">Open or download to view this file.</p>
            </div>
          )}
        </div>

        {total > 1 ? (
          <button
            type="button"
            aria-label="Next file"
            onClick={onNext}
            className={cn(BTN_ICON_OUTLINE, "hidden size-9 sm:inline-flex")}
          >
            <ChevronRight className="size-5" />
          </button>
        ) : null}
      </div>

      <div className="relative z-10 flex w-full max-w-3xl flex-wrap items-center justify-between gap-2 rounded-2xl border bg-card/95 p-2.5 shadow-xl backdrop-blur-md">
        <div className="flex flex-wrap items-center gap-1.5">
          <CopyButton text={file.url} label="Copy link" variant="primary" />
          <a data-btn="true" href={file.url} target="_blank" rel="noreferrer" className={cn(BTN_OUTLINE, "h-8")}>
            <ExternalLink className="size-3.5" />
            Open
          </a>
          <a data-btn="true" href={downloadUrl} className={cn(BTN_OUTLINE, "h-8")}>
            <Download className="size-3.5" />
            Download
          </a>
        </div>
        <div className="flex items-center gap-2">
          <FileExpirySelect file={file} options={ttlOptions} variant="pill" onChange={onChangeExpiry} />
          <InlineConfirm
            confirmLabel="Delete"
            confirmAriaLabel={`Confirm delete ${file.filename}`}
            onConfirm={onDelete}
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
    </div>
  );
}
