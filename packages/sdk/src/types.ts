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
  mailEnabled: boolean;
  filesBaseUrl: string;
  defaultFileTtl: string;
  maxFileTtl: string;
  allowNeverExpire: boolean;
  maxFileUploadBytes: number;
  maxChunkBytes: number;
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
}

/** Per-field admin override; null = platform default. */
export type QuotaOverrides = { [K in keyof QuotaLimits]: number | null };

export interface Usage {
  storageBytes: number;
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

/** Change-log position a mutation produced; the sync feed confirms it. */
export interface TxResult {
  txid: number;
}
