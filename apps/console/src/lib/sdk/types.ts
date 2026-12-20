// Wire types of the hoard core API (/_hoard/api/v1). Times are unix ms.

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
