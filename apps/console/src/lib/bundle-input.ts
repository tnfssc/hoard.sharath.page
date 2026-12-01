// Turns what a user picks or drops into bundle entries for @hoard/sdk's
// analyzeBundle / packTarGz. File contents are read lazily, so validation
// only reads function sources and packing reads each file once.
import type { BundleEntry } from "@hoard/sdk";

const ARCHIVE_RE = /\.(zip|tar\.gz|tgz)$/i;

/** True for a file name the server accepts as a bundle (it sniffs magic bytes too). */
export function isArchiveName(name: string): boolean {
  return ARCHIVE_RE.test(name);
}

function fileEntry(path: string, f: File): BundleEntry {
  return {
    path,
    kind: "file",
    size: f.size,
    mtime: Math.floor(f.lastModified / 1000),
    read: async () => new Uint8Array(await f.arrayBuffer()),
  };
}

/**
 * Entries from `<input type="file" webkitdirectory>`. Paths keep the picked
 * folder's name as the top directory; the server strips it.
 */
export function entriesFromFileList(files: FileList | File[]): BundleEntry[] {
  return Array.from(files, (f) => fileEntry(f.webkitRelativePath || f.name, f));
}

function readAllEntries(dir: FileSystemDirectoryEntry): Promise<FileSystemEntry[]> {
  const reader = dir.createReader();
  const out: FileSystemEntry[] = [];
  // readEntries returns batches (Chrome: 100 at a time) until an empty one.
  return new Promise((resolve, reject) => {
    const next = () =>
      reader.readEntries((batch) => {
        if (batch.length === 0) return resolve(out);
        out.push(...batch);
        next();
      }, reject);
    next();
  });
}

const asFile = (e: FileSystemFileEntry) => new Promise<File>((resolve, reject) => e.file(resolve, reject));

async function walk(entry: FileSystemEntry, prefix: string, out: BundleEntry[]): Promise<void> {
  const path = prefix ? `${prefix}/${entry.name}` : entry.name;
  if (entry.isFile) {
    out.push(fileEntry(path, await asFile(entry as FileSystemFileEntry)));
  } else if (entry.isDirectory) {
    out.push({ path: `${path}/`, kind: "dir", size: 0 });
    for (const child of await readAllEntries(entry as FileSystemDirectoryEntry)) await walk(child, path, out);
  }
}

/**
 * A drop is either one archive (uploaded as is) or folders/files (walked,
 * then packed client-side). Must be called synchronously in the drop
 * handler: DataTransfer items go stale after the event.
 */
export async function entriesFromDrop(dt: DataTransfer): Promise<{ archive?: File; entries?: BundleEntry[] }> {
  const roots = Array.from(dt.items)
    .filter((i) => i.kind === "file")
    .map((i) => i.webkitGetAsEntry())
    .filter((e): e is FileSystemEntry => e !== null);
  const only = dt.files.length === 1 ? dt.files[0] : undefined;
  if (only && isArchiveName(only.name) && !roots.some((r) => r.isDirectory)) return { archive: only };
  if (roots.length === 0) return { entries: entriesFromFileList(dt.files) };
  const entries: BundleEntry[] = [];
  for (const r of roots) await walk(r, "", entries);
  return { entries };
}
