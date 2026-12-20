// Mirror of server/internal/slug. Both run server/internal/slug/testdata/cases.json.

export const SLUG_MIN = 3;
export const SLUG_MAX = 40;

const RESERVED = new Set([
  "admin",
  "api",
  "app",
  "apps",
  "console",
  "hoard",
  "www",
  "static",
  "assets",
  "auth",
  "mail",
  "status",
  "system",
  "root",
  "default",
]);

/** Org slug: a valid label that isn't reserved (it sits directly under APPS_DOMAIN). Null when usable. */
export function slugProblem(s: string): string | null {
  const problem = labelProblem(s);
  if (problem) return problem;
  if (RESERVED.has(s)) return "That name is reserved.";
  return null;
}

/**
 * App label (`<label>.<org>.<APPS_DOMAIN>`): slug syntax without the reserved list, which only guards
 * names directly under APPS_DOMAIN. Null when usable.
 */
export function labelProblem(s: string): string | null {
  if (s.length < SLUG_MIN || s.length > SLUG_MAX) return `Use ${SLUG_MIN} to ${SLUG_MAX} characters.`;
  if (!/^[a-z](?:[a-z0-9]|-(?!-))*$/.test(s) || s.endsWith("-")) {
    return "Use only lowercase letters, digits and single hyphens, starting with a letter.";
  }
  return null;
}

/** Derives a candidate slug from a display name; may still fail slugProblem. */
export function slugFromName(name: string): string {
  let out = "";
  let dash = false;
  for (const c of name.toLowerCase()) {
    if (/[a-z0-9]/.test(c)) {
      if (dash && out.length > 0) out += "-";
      dash = false;
      out += c;
    } else {
      dash = true;
    }
  }
  out = out.replace(/^[0-9-]+/, "");
  if (out.length > SLUG_MAX) out = out.slice(0, SLUG_MAX);
  return out.replace(/-+$/, "");
}
