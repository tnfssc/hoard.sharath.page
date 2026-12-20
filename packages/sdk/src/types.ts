// Wire types of the hoard core API (/_hoard/api/v1). They mirror the Go JSON
// in server/internal/{api,store,quota}; docs/core-api.md is the reference.
// Times are unix milliseconds. Row shapes match the `changes` log rows so a
// future sync collection can reuse them.

export type Role = "admin" | "member";

export interface Org {
  id: string;
  slug: string;
  name: string;
  defaultFileTtl: string;
  createdAt: number;
  updatedAt: number;
}

export interface Membership extends Org {
  role: Role;
}

export interface MeUser {
  id: string;
  email: string;
  name: string;
  platformAdmin: boolean;
}

export interface Me {
  user: MeUser | null;
  via?: "session" | "api_key";
  activeOrg: Membership | null;
  orgs: Membership[];
}

export interface PublicConfig {
  signupMode: "open" | "invite";
  needsBootstrap: boolean;
  baseUrl: string;
  /** Apps, functions and connectors are parked unless ENABLE_APPS=true. */
  appsEnabled: boolean;
  /**
   * App URL with `{label}` and `{org}` (org slug) placeholders, e.g. `http://{label}.{org}.hoard.localhost:3000/`;
   * "" when hosting is off.
   */
  appUrlTemplate: string;
  /** SMTP is configured: "Forgot password" works and invites are emailed. */
  mailEnabled: boolean;
  /** Origin where /f/... public file links are served (same as baseUrl unless FILES_DOMAIN is set). */
  filesBaseUrl: string;
  /** Server default TTL for uploaded files ("3d", "7d", "never", ...). */
  defaultFileTtl: string;
  /** Server maximum TTL ("" when unlimited). */
  maxFileTtl: string;
  /** Whether uploads may opt into never expiring. */
  allowNeverExpire: boolean;
  /** Max size of one uploaded file in bytes. */
  maxFileUploadBytes: number;
  /** Max size of a single upload request / chunk in bytes. */
  maxChunkBytes: number;
  /** Recommended chunk size for large browser/CLI uploads in bytes. */
  chunkSizeBytes: number;
}

export interface Member {
  id: string;
  orgId: string;
  userId: string;
  role: Role;
  createdAt: number;
  email: string;
  name: string;
}

export interface Invitation {
  id: string;
  orgId: string;
  email: string;
  role: Role;
  status: "pending" | "accepted" | "revoked";
  inviterId: string;
  createdAt: number;
  expiresAt: number;
  url: string;
}

export interface PublicInvitation {
  id: string;
  email: string;
  role: Role;
  status: Invitation["status"];
  expired: boolean;
  org: { name: string; slug: string };
}

export interface ApiKey {
  id: string;
  orgId: string;
  userId: string;
  name: string;
  prefix: string;
  createdAt: number;
  lastUsedAt: number | null;
  revokedAt: number | null;
}

export interface QuotaLimits {
  storageBytes: number;
  maxApps: number;
  fnRequestsPerDay: number;
  cpuMsPerRequest: number;
}

/** Per-field admin override; null = platform default. */
export type QuotaOverrides = { [K in keyof QuotaLimits]: number | null };

export interface Usage {
  storageBytes: number;
  apps: number;
  fnRequestsToday: number;
}

export interface AdminStats {
  users: number;
  bannedUsers: number;
  platformAdmins: number;
  orgs: number;
  activeSessions: number;
  activeApiKeys: number;
  pendingInvitations: number;
  storageBytes: number;
  apps: number;
  files: number;
}

export interface FileItem {
  id: string;
  orgId: string;
  uploadedBy: string;
  uploaderName: string;
  uploaderEmail: string;
  filename: string;
  contentType: string;
  size: number;
  sha256: string;
  expiresAt: number | null;
  createdAt: number;
  updatedAt: number;
  url: string;
}

export interface UploadProgress {
  loaded: number;
  total: number;
  chunkIndex?: number;
  totalChunks?: number;
}

export interface AdminUser {
  id: string;
  email: string;
  name: string;
  platformAdmin: boolean;
  adminViaEnv: boolean;
  bannedAt: number | null;
  banReason: string | null;
  createdAt: number;
  orgs: number;
}

export interface AdminOrg extends Org {
  members: number;
  overrides: QuotaOverrides;
  usage: Usage;
  limits: QuotaLimits;
}

// Live sync shapes (GET /sync/{shape}). Rows of members, invitations,
// api_keys, my_orgs (Membership) and admin_users (AdminUser) are the REST
// types above; these are the shapes without a REST twin.

/** `usage` shape: one row per org, keyed by orgId. */
export interface UsageRow extends Usage {
  orgId: string;
  updatedAt: number;
}

/** `org_quotas` / `admin_org_quotas` shapes: keyed by orgId. */
export interface OrgQuotaRow {
  orgId: string;
  overrides: QuotaOverrides;
  limits: QuotaLimits;
  /** Platform defaults; only on `admin_org_quotas`. */
  defaults?: QuotaLimits;
  updatedAt: number;
}

/** `admin_orgs` shape: join `admin_org_quotas` on orgId for limits. */
export interface AdminOrgRow extends Org {
  members: number;
  usage: Usage;
}

// Apps (data plane).

/**
 * Who may open an app. Stored as JSON on the app; enforced by the access
 * gateway. `@domain` entries in `emails` match every address at that domain.
 */
export type AccessPolicy =
  { mode: "public" } | { mode: "org" } | { mode: "allowlist"; emails?: string[]; orgMembers?: boolean };

export interface App {
  id: string;
  orgId: string;
  /** Whole first DNS label of the app host, globally unique. */
  label: string;
  name: string;
  accessPolicy: AccessPolicy;
  activeDeploymentId: string | null;
  kvBytes: number;
  /** Function logs are recorded (off by default; see docs/logs.md). */
  logsEnabled: boolean;
  createdBy: string;
  createdAt: number;
  updatedAt: number;
  /** Public URL; "" or absent when app hosting is off. */
  url?: string;
}

export interface Deployment {
  id: string;
  appId: string;
  orgId: string;
  createdBy: string;
  createdAt: number;
  fileCount: number;
  size: number;
  /** `pruned` deployments have no files left and can't be activated. */
  status: "ready" | "pruned";
  source: "bundle" | "file" | "delete";
  note: string;
  /** Only on REST lists; live rows compare with the app's activeDeploymentId. */
  active?: boolean;
}

export interface DeployResult extends TxResult {
  app: App;
  deployment: Deployment;
}

export interface UsageCounters {
  /** Function invocations (what the daily request quota counts). */
  requests: number;
  staticRequests: number;
  wallMs: number;
  cpuMs: number;
  /** Bytes sent to visitors plus bytes moved by outbound subrequests. */
  egressBytes: number;
  subrequests: number;
}

/** `GET /usage/daily` and `GET /apps/{id}/usage` row. */
export interface UsageDay extends UsageCounters {
  appId: string;
  /** UTC day, `YYYY-MM-DD`. */
  day: string;
}

/** `usage_daily` shape: keyed `${appId}/${day}`, last 31 UTC days. */
export type UsageDailyRow = UsageDay;

/** `apps` / `admin_apps` shapes. */
export interface AppRow extends App {
  url: string;
  activeDeployment: { id: string; createdAt: number; size: number; fileCount: number } | null;
  /** Today's (UTC) counters; announced at most once a minute. */
  today: Pick<UsageCounters, "requests" | "staticRequests" | "cpuMs" | "egressBytes">;
}

/** Change-log position a mutation produced; the sync feed confirms it. */
export interface TxResult {
  txid: number;
}

// Access (docs/access.md).

/** One browser signed in to one protected app (`GET /access/sessions`). */
export interface AppSession {
  id: string;
  appId: string;
  /** `<label>.<org>.<APPS_DOMAIN>`; absent when the app was deleted or app hosting is off. */
  appHost?: string;
  appName: string;
  createdAt: number;
  expiresAt: number;
  ip: string;
  userAgent: string;
}

// Connectors (docs/connectors.md). No response ever carries a secret.

export type ConnectionScope = "org" | "owner";
export type ConnectionKind = "secret" | "composio" | "mcp";
/** Connections are usable as soon as they are stored. */
export type ConnectionStatus = "ready";

/** How a secret connection attaches its credential upstream. */
export type ConnectionAuth =
  { type: "bearer" } | { type: "header"; header: string; prefix?: string } | { type: "basic"; username?: string };

/** `connections` shape row and REST connection (metadata only). */
export interface Connection {
  id: string;
  orgId: string;
  scope: ConnectionScope;
  /** Set for owner connections: the member whose account it is. */
  ownerId?: string;
  /** Live rows only: the owner's name and email (admins list members' connections). */
  ownerName?: string;
  ownerEmail?: string;
  name: string;
  /** `org:<name>` or `owner:<name>`, what hoard.json references. */
  ref: string;
  kind: ConnectionKind;
  baseUrl: string;
  auth?: ConnectionAuth;
  status: ConnectionStatus;
  lastError?: string;
  createdBy: string;
  createdAt: number;
  updatedAt: number;
  lastUsedAt: number | null;
}

export type CreateConnectionBody =
  | {
      name: string;
      scope: ConnectionScope;
      kind: "secret";
      baseUrl: string;
      secret: string;
      auth?: ConnectionAuth;
    }
  | {
      name: string;
      scope: ConnectionScope;
      /** A Composio project API key; hoard pins the URL and header. */
      kind: "composio";
      secret: string;
    };

export interface ApiProblem {
  code: string;
  message: string;
}

/** `POST /connectors/connections/{id}/test`: never the upstream body. */
export interface ConnectionTestResult {
  ok: boolean;
  status?: number;
  error?: ApiProblem;
  durationMs: number;
}

/** One hoard.json binding of an app's active deployment, resolved now. */
export interface BindingStatus {
  name: string;
  connection: string;
  allow: string[];
  readOnly: boolean;
  /** Composio bindings: who calls act as (one identity per app, or the signed-in visitor). */
  as?: "app" | "viewer";
  /** A call through this binding would reach the upstream. */
  ok: boolean;
  /** Only when the caller may see the connection. */
  connectionId?: string;
  status?: ConnectionStatus;
  error?: ApiProblem;
}

/** `GET /apps/{id}/connectors`. */
export interface AppConnectors {
  deploymentId: string | null;
  deployerId?: string;
  publicData: boolean;
  /** An app-wide problem that fails every call. */
  error?: ApiProblem;
  bindings: BindingStatus[];
}
