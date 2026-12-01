import { describe, expect, it } from "vitest";

import { analyzeBundle, checkArchiveSize, packTarGz, readArchive, type BundleEntry } from "./bundle";

const enc = new TextEncoder();

function file(path: string, text: string): BundleEntry {
  const bytes = enc.encode(text);
  return { path, kind: "file", size: bytes.length, read: () => Promise.resolve(bytes) };
}

const FN = "export default async function (req) { return new Response('ok'); }";

const messages = (r: Awaited<ReturnType<typeof analyzeBundle>>, level: "error" | "warning") =>
  r.issues.filter((i) => i.level === level).map((i) => `${i.path}: ${i.message}`);

describe("analyzeBundle", () => {
  it("accepts a clean app", async () => {
    const r = await analyzeBundle([file("index.html", "<h1>hi</h1>"), file("api/hello.js", FN)]);
    expect(r.issues).toEqual([]);
    expect(r.files).toBe(2);
    expect(r.functions).toEqual(["api/hello.js"]);
  });

  it("strips one shared top directory like the server", async () => {
    const r = await analyzeBundle([
      { path: "myapp/", kind: "dir", size: 0 },
      file("myapp/index.html", "x"),
      file("myapp/api/a.js", FN),
    ]);
    expect(r.issues).toEqual([]);
    expect(r.functions).toEqual(["api/a.js"]);
  });

  it("refuses unsafe paths and links", async () => {
    const r = await analyzeBundle([
      file("index.html", "x"),
      file("../evil", "x"),
      file("/abs", "x"),
      { path: ".git/hooks/link", kind: "link", size: 0 },
    ]);
    expect(messages(r, "error").map((m) => m.split(":")[0])).toEqual(["../evil", "/abs", ".git/hooks/link"]);
  });

  it("warns about skipped dotfiles and a missing index.html", async () => {
    const r = await analyzeBundle([file("about.html", "x"), file(".env", "S=1"), file("__MACOSX/._a", "x")]);
    expect(r.errors).toBe(0);
    expect(messages(r, "warning").map((m) => m.split(":")[0])).toEqual([".env", "__MACOSX", "index.html"]);
    expect(r.files).toBe(1);
  });

  it("checks function sources", async () => {
    const r = await analyzeBundle([
      file("index.html", "x"),
      file("api/a.js", `import x from "./b.js";\n${FN}`),
      file("api/b.js", "// export default nothing\nconst x = 1;"),
      file("api/readme.md", "x"),
    ]);
    expect(messages(r, "error")).toEqual([
      expect.stringMatching(/^api\/a\.js: Imports another module/),
      expect.stringMatching(/^api\/b\.js: No default export/),
    ]);
    expect(messages(r, "warning")).toEqual([expect.stringMatching(/^api\/readme\.md: Not reachable/)]);
  });

  it("refuses empty bundles and file/directory clashes", async () => {
    expect((await analyzeBundle([{ path: "a/", kind: "dir", size: 0 }])).errors).toBe(1);
    const r = await analyzeBundle([file("index.html", "x"), file("a", "x"), file("a/b", "x")]);
    expect(messages(r, "error")).toEqual([expect.stringMatching(/^a: Used as both/)]);
  });

  it("checks the archive size", () => {
    expect(checkArchiveSize(1024)).toBeNull();
    expect(checkArchiveSize(101 * 1024 * 1024)?.level).toBe("error");
  });
});

describe("tar.gz", () => {
  it("round-trips through packTarGz and readArchive, dropping dotfiles", async () => {
    const long = `deep/${"d".repeat(120)}/${"f".repeat(110)}.html`;
    const blob = await packTarGz([
      file("site/index.html", "<h1>hi</h1>"),
      file("site/api/x.js", FN),
      file(`site/${long}`, "long"),
      file("site/.git/config", "x"),
    ]);
    const entries = await readArchive(blob);
    expect(entries.map((e) => e.path).sort()).toEqual(["site/api/x.js", "site/index.html", `site/${long}`].sort());
    const index = entries.find((e) => e.path === "site/index.html");
    expect(new TextDecoder().decode(await index?.read?.())).toBe("<h1>hi</h1>");
    const r = await analyzeBundle(entries);
    expect(r.issues).toEqual([]);
    expect(r.functions).toEqual(["api/x.js"]);
  });

  it("rejects things that are not archives", async () => {
    await expect(readArchive(new Blob(["hello"]))).rejects.toThrow(/zip or \.tar\.gz/);
  });
});

/** A stored (uncompressed) zip with Unix modes in the external attributes. */
function zip(entries: { name: string; data?: string; mode: number }[]): Blob {
  const parts: Uint8Array[] = [];
  const central: Uint8Array[] = [];
  let offset = 0;
  for (const e of entries) {
    const name = enc.encode(e.name);
    const data = enc.encode(e.data ?? "");
    const lh = new DataView(new ArrayBuffer(30));
    lh.setUint32(0, 0x04034b50, true);
    lh.setUint16(4, 20, true);
    lh.setUint32(18, data.length, true);
    lh.setUint32(22, data.length, true);
    lh.setUint16(26, name.length, true);
    parts.push(new Uint8Array(lh.buffer), name, data);
    const ch = new DataView(new ArrayBuffer(46));
    ch.setUint32(0, 0x02014b50, true);
    ch.setUint16(4, (3 << 8) | 20, true); // made by Unix
    ch.setUint16(6, 20, true);
    ch.setUint32(20, data.length, true);
    ch.setUint32(24, data.length, true);
    ch.setUint16(28, name.length, true);
    ch.setUint32(38, (e.mode << 16) >>> 0, true);
    ch.setUint32(42, offset, true);
    central.push(new Uint8Array(ch.buffer), name);
    offset += 30 + name.length + data.length;
  }
  const cdSize = central.reduce((n, c) => n + c.length, 0);
  const eocd = new DataView(new ArrayBuffer(22));
  eocd.setUint32(0, 0x06054b50, true);
  eocd.setUint16(8, entries.length, true);
  eocd.setUint16(10, entries.length, true);
  eocd.setUint32(12, cdSize, true);
  eocd.setUint32(16, offset, true);
  return new Blob([...parts, ...central, new Uint8Array(eocd.buffer)] as BlobPart[]);
}

describe("zip", () => {
  it("lists entries, reads stored files and flags symlinks", async () => {
    const entries = await readArchive(
      zip([
        { name: "app/", mode: 0o040755 },
        { name: "app/index.html", data: "<p>z</p>", mode: 0o100644 },
        { name: "app/link", data: "index.html", mode: 0o120777 },
      ]),
    );
    expect(entries.map((e) => [e.path, e.kind])).toEqual([
      ["app/", "dir"],
      ["app/index.html", "file"],
      ["app/link", "link"],
    ]);
    expect(new TextDecoder().decode(await entries[1]?.read?.())).toBe("<p>z</p>");
    const r = await analyzeBundle(entries);
    expect(messages(r, "error")).toEqual([expect.stringMatching(/^app\/link: Links aren't allowed/)]);
  });
});
