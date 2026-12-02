import type { Connection, ConnectionAuth, ConnectionStatus } from "@hoard/sdk";

/** Client mirror of the server's connection and OAuth client name rule. */
const NAME_RE = /^[a-z][a-z0-9-]{0,62}$/;

export function nameProblem(name: string): string | null {
  if (name === "") return "Enter a name.";
  if (!NAME_RE.test(name)) return "Lowercase letters, digits and hyphens, starting with a letter (up to 63).";
  return null;
}

/**
 * Light check of a connection's API base; the server re-checks (https only,
 * unless the instance allows private addresses for development).
 */
export function baseUrlProblem(raw: string): string | null {
  const value = raw.trim();
  if (value === "") return "Enter the API's base URL.";
  let u: URL;
  try {
    u = new URL(value);
  } catch {
    return "Enter an absolute URL like https://api.example.com.";
  }
  if (u.protocol !== "https:" && u.protocol !== "http:") return "Use an https:// URL.";
  if (u.username || u.password || u.search || u.hash) return "No credentials, query or fragment in the base URL.";
  return null;
}

const HEADER_RE = /^[A-Za-z0-9!#$%&'*+.^_|~-]{1,64}$/;

export function headerProblem(header: string): string | null {
  if (!HEADER_RE.test(header)) return 'Enter a header name, like "X-Api-Key".';
  if (/^(cookie|host|x-forwarded-.*|x-hoard-.*)$/i.test(header)) return `${header} can't carry the credential.`;
  return null;
}

/** "Bearer token", "X-Api-Key header", "Basic auth as ana". */
export function authSummary(c: Pick<Connection, "kind" | "auth" | "oauthClient">): string {
  if (c.kind === "oauth2") return c.oauthClient ? `OAuth via ${c.oauthClient}` : "OAuth";
  if (c.kind === "mcp") return "MCP";
  if (c.kind === "composio") return "Composio API key";
  const a: ConnectionAuth | undefined = c.auth;
  if (!a || a.type === "bearer") return "Bearer token";
  if (a.type === "header") return `${a.header} header`;
  return a.username ? `Basic auth as ${a.username}` : "Basic auth";
}

export const STATUS_LABEL: Record<ConnectionStatus, string> = {
  ready: "Ready",
  pending: "Not connected",
  error: "Needs attention",
};

/** Scopes from free text (spaces, commas, new lines), de-duplicated. */
export function splitScopes(text: string): string[] {
  return [...new Set(text.split(/[\s,]+/).filter(Boolean))];
}

/** OAuth providers with built-in endpoints; "custom" brings its own. */
export const PROVIDERS = [
  { id: "github", label: "GitHub" },
  { id: "slack", label: "Slack" },
  { id: "linear", label: "Linear" },
  { id: "google", label: "Google" },
  { id: "custom", label: "Custom" },
] as const;

export type ProviderId = (typeof PROVIDERS)[number]["id"];

export function providerLabel(preset: string | undefined): string {
  return PROVIDERS.find((p) => p.id === preset)?.label ?? "Custom";
}

/**
 * The query the OAuth callback appends to returnTo:
 * `?connection=owner:github&status=connected|error&error=…`.
 */
export interface OAuthReturn {
  connection?: string;
  status?: "connected" | "error";
  error?: string;
}

export function parseOAuthReturn(search: Record<string, unknown>): OAuthReturn {
  const str = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);
  const status = search.status === "connected" || search.status === "error" ? search.status : undefined;
  return { connection: str(search.connection), status, error: str(search.error) };
}
