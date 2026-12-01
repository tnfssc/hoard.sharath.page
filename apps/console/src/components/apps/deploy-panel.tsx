import {
  BUNDLE_LIMITS,
  analyzeBundle,
  checkArchiveSize,
  packTarGz,
  readArchive,
  type BundleEntry,
  type BundleReport,
} from "@hoard/sdk";
import { Alert, AlertDescription, AlertTitle } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import { formatBytes, formatNumber } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { cn } from "@hoard/ui/lib/utils";
import { useMutation } from "@tanstack/react-query";
import { CircleAlert, FileArchive, FolderOpen, TriangleAlert, Upload } from "lucide-react";
import { useRef, useState, type DragEvent } from "react";
import { toast } from "sonner";

import { entriesFromDrop, entriesFromFileList, isArchiveName } from "@/lib/bundle-input";
import { hoard } from "@/lib/hoard";
import { useLive } from "@/lib/live";

/** What the user picked, checked locally before anything is uploaded. */
interface Picked {
  name: string;
  /** An archive is uploaded as-is; a folder is packed to tar.gz first. */
  archive?: File;
  entries: BundleEntry[];
  report: BundleReport;
}

async function inspect(name: string, archive: File | undefined, entries: BundleEntry[]): Promise<Picked> {
  const report = await analyzeBundle(entries);
  const tooBig = archive ? checkArchiveSize(archive.size) : null;
  if (tooBig) {
    report.issues.unshift(tooBig);
    report.errors++;
  }
  return { name, archive, entries, report };
}

/**
 * Upload a new deployment: drop or pick a .zip/.tar.gz, or a folder (packed
 * to tar.gz in the browser). The server's bundle rules run here first, so
 * mistakes show before a 100 MB upload. Deploying is request/response; the
 * deployments list and the app row pick the result up from the live feed.
 */
export function DeployPanel({ appId }: { appId: string }) {
  const { deployments } = useLive();
  const [picked, setPicked] = useState<Picked | null>(null);
  const [checking, setChecking] = useState(false);
  const [readError, setReadError] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  const archiveInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);

  async function check(load: () => Promise<Picked>) {
    setChecking(true);
    setReadError(null);
    setPicked(null);
    deploy.reset();
    try {
      setPicked(await load());
    } catch (err) {
      setReadError(err instanceof Error ? err.message : "Could not read that bundle.");
    } finally {
      setChecking(false);
    }
  }

  const pickArchive = (file: File) => check(async () => inspect(file.name, file, await readArchive(file)));
  const pickFolder = (name: string, entries: BundleEntry[]) => check(() => inspect(name, undefined, entries));

  const deploy = useMutation({
    mutationFn: async (p: Picked) => {
      const body = p.archive ?? (await packTarGz(p.entries));
      if (!p.archive) {
        const tooBig = checkArchiveSize(body.size);
        if (tooBig) throw new Error(tooBig.message);
      }
      const res = await hoard.apps.deploy(appId, body);
      await deployments.utils.awaitTxId(res.txid);
      return res;
    },
    onSuccess: (res) => {
      setPicked(null);
      toast.success(`Deployed ${plural(res.deployment.fileCount, "file")}`);
    },
  });

  function onDrop(e: DragEvent) {
    e.preventDefault();
    setDragging(false);
    // DataTransfer is only readable during the event: start reading now.
    const dropped = entriesFromDrop(e.dataTransfer);
    void check(async () => {
      const { archive, entries } = await dropped;
      if (archive) return inspect(archive.name, archive, await readArchive(archive));
      if (entries?.length) return inspect(topName(entries) ?? "folder", undefined, entries);
      throw new Error("Drop a .zip or .tar.gz file, or a folder.");
    });
  }

  const busy = checking || deploy.isPending;
  const report = picked?.report;

  return (
    <section className="space-y-3" aria-labelledby="deploy-heading">
      <h2 id="deploy-heading" className="text-lg font-semibold tracking-tight">
        Deploy
      </h2>
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
        className={cn(
          "flex flex-col items-center gap-3 rounded-lg border border-dashed px-4 py-8 text-center transition-colors",
          dragging && "border-primary bg-accent",
        )}
      >
        <Upload className="size-6 text-muted-foreground" aria-hidden />
        <div className="space-y-1">
          <p className="text-sm font-medium">Drop a .zip, .tar.gz or a folder</p>
          <p className="text-xs text-muted-foreground">
            Static files plus functions in <code>api/</code>. Up to {formatNumber(BUNDLE_LIMITS.files)} files,{" "}
            {formatBytes(BUNDLE_LIMITS.extractBytes)} unpacked. It replaces the live version; older ones stay for
            rollback.
          </p>
        </div>
        <div className="flex flex-wrap justify-center gap-2">
          <Button variant="outline" size="sm" disabled={busy} onClick={() => archiveInput.current?.click()}>
            <FileArchive />
            Choose archive
          </Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => folderInput.current?.click()}>
            <FolderOpen />
            Choose folder
          </Button>
        </div>
        <input
          ref={archiveInput}
          type="file"
          accept=".zip,.tar.gz,.tgz,application/zip,application/gzip"
          className="sr-only"
          tabIndex={-1}
          aria-hidden
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (!f) return;
            if (!isArchiveName(f.name)) {
              setReadError("Pick a .zip or .tar.gz file.");
              return;
            }
            void pickArchive(f);
          }}
        />
        <input
          ref={(el) => {
            folderInput.current = el;
            // Not in React's typings; the folder picker needs it.
            el?.setAttribute("webkitdirectory", "");
          }}
          type="file"
          multiple
          className="sr-only"
          tabIndex={-1}
          aria-hidden
          onChange={(e) => {
            const files = Array.from(e.target.files ?? []);
            e.target.value = "";
            if (files.length === 0) return;
            const entries = entriesFromFileList(files);
            void pickFolder(topName(entries) ?? "folder", entries);
          }}
        />
      </div>

      <div aria-live="polite" className="space-y-3">
        {checking ? <p className="text-sm text-muted-foreground">Checking bundle…</p> : null}
        {readError ? (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertTitle>Can't use that bundle</AlertTitle>
            <AlertDescription>{readError}</AlertDescription>
          </Alert>
        ) : null}
        {picked && report ? (
          <div className="space-y-3 rounded-lg border p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="truncate font-medium">{picked.name}</div>
                <div className="text-xs text-muted-foreground">
                  {plural(report.files, "file")}, {formatBytes(report.totalBytes)}
                  {report.functions.length ? `, ${plural(report.functions.length, "function")}` : ""}
                  {" · "}
                  {report.errors ? plural(report.errors, "error") : "no errors"}
                  {report.warnings ? `, ${plural(report.warnings, "warning")}` : ""}
                </div>
              </div>
              <div className="flex gap-2">
                <Button variant="ghost" size="sm" disabled={deploy.isPending} onClick={() => setPicked(null)}>
                  Cancel
                </Button>
                <Button
                  size="sm"
                  disabled={report.errors > 0 || deploy.isPending}
                  onClick={() => deploy.mutate(picked)}
                >
                  {deploy.isPending ? (picked.archive ? "Uploading…" : "Packing and uploading…") : "Deploy"}
                </Button>
              </div>
            </div>
            {report.issues.length ? (
              <ul className="max-h-60 space-y-1.5 overflow-auto text-sm">
                {report.issues.map((i, n) => (
                  <li key={n} className="flex gap-2">
                    {i.level === "error" ? (
                      <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-label="Error" />
                    ) : (
                      <TriangleAlert className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-label="Warning" />
                    )}
                    <span className="min-w-0">
                      <code className="font-mono text-xs break-all">{i.path}</code>{" "}
                      <span className="text-muted-foreground">{i.message}</span>
                    </span>
                  </li>
                ))}
              </ul>
            ) : null}
            {deploy.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(deploy.error, errorText(deploy.error))}</AlertDescription>
              </Alert>
            ) : null}
          </div>
        ) : null}
      </div>
    </section>
  );
}

function plural(n: number, word: string): string {
  return `${formatNumber(n)} ${word}${n === 1 ? "" : "s"}`;
}

/** The single top folder of a picked or dropped folder, for display. */
function topName(entries: BundleEntry[]): string | undefined {
  const top = entries[0]?.path.split("/")[0];
  return top && entries.every((e) => e.path.split("/")[0] === top) ? top : undefined;
}

/** Local errors (packing, size) are ours and safe to show. */
function errorText(err: unknown): string | undefined {
  return err instanceof Error && err.name !== "HoardApiError" ? err.message : undefined;
}
