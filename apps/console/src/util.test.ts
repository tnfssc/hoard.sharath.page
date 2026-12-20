import { describe, expect, it } from "vitest";

import { HoardApiError, extractErrorMessage, humanError } from "./api";
import {
  allowedTtlOptions,
  expiryLabel,
  fileExtension,
  formatBytes,
  formatTtlLabel,
  matchesFilter,
  mediaKind,
  percentUsed,
  relativeTime,
} from "./util";

describe("formatters and media helpers", () => {
  it("formats byte sizes and percentages cleanly", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(12 * 1024 * 1024)).toBe("12 MB");
    expect(percentUsed(250, 1000)).toBe(25);
    expect(percentUsed(1500, 1000)).toBe(100);
    expect(percentUsed(10, 0)).toBe(0);
  });

  it("formats relative times and expiry labels", () => {
    const now = 1_700_000_000_000;
    expect(relativeTime(null, now)).toBe("Never");
    expect(relativeTime(now - 10_000, now)).toBe("just now");
    expect(relativeTime(now - 5 * 60_000, now)).toBe("5m ago");
    expect(relativeTime(now - 3 * 3_600_000, now)).toBe("3h ago");
    expect(relativeTime(now - 4 * 86_400_000, now)).toBe("4d ago");

    expect(expiryLabel(null, now)).toBe("Never expires");
    expect(expiryLabel(now - 1000, now)).toBe("Expired");
    expect(expiryLabel(now + 20 * 60_000, now)).toBe("Expires in 20m");
    expect(expiryLabel(now + 6 * 3_600_000, now)).toBe("Expires in 6h");
    expect(expiryLabel(now + 5 * 86_400_000, now)).toBe("Expires in 5d");
  });

  it("filters TTL options by maxFileTtl and allowNeverExpire", () => {
    const all = allowedTtlOptions({ allowNeverExpire: true });
    expect(all.some((o) => o.value === "never")).toBe(true);
    expect(all.some((o) => o.value === "30d")).toBe(true);

    const capped = allowedTtlOptions({ maxFileTtl: "7d", allowNeverExpire: false });
    expect(capped.map((o) => o.value)).toEqual(["1h", "24h", "3d", "7d"]);
    expect(formatTtlLabel("never")).toBe("Never expire");
    expect(formatTtlLabel("7d")).toBe("7 days");
  });

  it("classifies media kinds, extensions, and filter matches", () => {
    expect(mediaKind("video/mp4")).toBe("video");
    expect(mediaKind("image/png")).toBe("image");
    expect(mediaKind("image/svg+xml")).toBe("other");
    expect(mediaKind("audio/mpeg")).toBe("audio");
    expect(fileExtension("clip.mp4")).toBe("MP4");
    expect(fileExtension("README")).toBe("FILE");

    const vid = { filename: "demo.mp4", contentType: "video/mp4" };
    expect(matchesFilter(vid, "all", "")).toBe(true);
    expect(matchesFilter(vid, "video", "demo")).toBe(true);
    expect(matchesFilter(vid, "image", "")).toBe(false);
    expect(matchesFilter(vid, "video", "photo")).toBe(false);
  });

  it("extracts API error messages cleanly", () => {
    expect(extractErrorMessage('{"error":{"code":"quota","message":"Storage full."}}')).toEqual({
      code: "quota",
      message: "Storage full.",
    });
    expect(extractErrorMessage("<html>502</html>")).toBeNull();
    expect(humanError(new HoardApiError(400, "invalid", "Bad TTL."))).toBe("Bad TTL.");
    expect(humanError(null, "Fallback.")).toBe("Fallback.");
  });
});
