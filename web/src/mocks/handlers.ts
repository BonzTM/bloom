import type { Calendar } from "../features/requests/api/calendar-schemas.js";
import { createBackupHandlers } from "./backup-handlers.js";
import { createConnectionsHandlers } from "./connections-handlers.js";
import {
  createDownloadClientHandlers,
  resetMockDownloadClients,
} from "./download-client-handlers.js";
import {
  createDownloadHandlers,
  resetMockDownloads,
} from "./download-handlers.js";
import {
  createIndexerHandlers,
  mockHelperConnections,
  resetMockIndexers,
} from "./indexer-handlers.js";
import {
  createReleaseHandlers,
  resetMockReleases,
} from "./release-handlers.js";
import { createContactHandlers, resetMockContact } from "./contact-handlers.js";
import { createReportHandlers, resetMockReports } from "./report-handlers.js";
import { createPeopleHandlers, mockLibraryChoices } from "./people-handlers.js";
import {
  http,
  HttpResponse,
  type HttpResponseResolver,
  type PathParams,
} from "msw";
import { z } from "zod/v4";
import type { NotificationPreference } from "../features/notifications/api/notification-schemas.js";
import type { ProbeFailureReason } from "../lib/api/errors.js";
import {
  knownPermissions,
  loginRequestSchema,
  type Account,
  type KnownPermission,
  type Session,
} from "../features/auth/api/auth-schemas.js";
import {
  registerMediaServerRequestSchema,
  type MediaServer,
  type RegisterMediaServerRequest,
  publicUrlSchema,
  replaceExclusionsRequestSchema,
} from "../features/media-servers/api/media-servers-schemas.js";
import {
  acceptInviteRequestSchema,
  createInviteRequestSchema,
  INVITE_CODE_PATTERN,
  type Invite,
  type ProvisioningFailure,
  type CreateInviteRequest,
} from "../features/invites/api/invites-schemas.js";
import type {
  HistoryWatch,
  PlaybackPosition,
  StreamDetails,
  Watch,
  TimelineEntry,
} from "../features/playback/api/playback-schemas.js";
import {
  deleteWatchesRequestSchema,
  sessionMessageSchema,
} from "../features/playback/api/playback-schemas.js";
import {
  registerDownloadManagerRequestSchema,
  type DownloadManager,
  type DownloadManagerOptions,
} from "../features/requests/api/download-manager-schemas.js";
import { searchKindSchema } from "../features/requests/api/search-schemas.js";
import {
  createDiscoveryHandlers,
  mockCollectionRef,
  mockSearch,
} from "./discovery-handlers.js";
import {
  createMediaRequestSchema,
  type MetadataSeries,
  type MetadataDetails,
  type MetadataRequestState,
  type MetadataDiscoverTitle,
  type MetadataTitle,
  type TitleAvailability,
} from "../features/requests/api/metadata-schemas.js";
import {
  mediaKindSchema,
  metadataKeyRequestSchema,
  requestDecisionSchema,
  requestProfileInputSchema,
  requestStatusSchema,
  type MediaRequest,
  type RequestProfile,
} from "../features/requests/api/requests-schemas.js";
import {
  requestQuotaInputSchema,
  type RequestQuota,
} from "../features/roles/api/quota-schemas.js";
import type {
  AccountMediaUser,
  MediaServerUser,
} from "../features/playback/api/stats-schemas.js";
import {
  channelRequestSchema,
  type ChannelRequest,
  type Delivery,
  type NotificationChannel,
  notificationEventTypeSchema,
  notificationPreferencesSchema,
} from "../features/notifications/api/notification-schemas.js";
import type { ImportJob } from "../features/imports/api/imports-schemas.js";
import type { CatalogItem } from "../features/catalog/api/catalog-schemas.js";
import type { Role } from "../features/roles/api/roles-schemas.js";
import type { AdminAccount } from "../features/accounts/api/accounts-schemas.js";
import { AuthorityMock } from "./authority.js";
import {
  mediaSignInForNewUsers,
  mediaSignInProviders,
  resetMockSignIn,
  signInHandlers,
} from "./sign-in.js";
import { signupHelpForGuests, signupHelpHandlers } from "./signup-help.js";
import type { VersionInfo } from "../features/system/api/system-schemas.js";

export const mockVersion: VersionInfo = {
  name: "bloom",
  version: "0.1.0-dev",
  commit: "0123456789abcdef0123456789abcdef01234567",
};

export const mockAccount: Account = {
  id: "0b6c3d2e-1111-4a2b-9c3d-000000000001",
  username: "admin",
};

// The server's permission catalog in the sorted order `/me` answers with.
export const allPermissions: readonly KnownPermission[] = [
  ...knownPermissions,
].sort();

export const mockSession: Session = {
  account: mockAccount,
  roles: ["admin"],
  permissions: [...allPermissions],
};

// Roles the mock server lists: the built-in ones plus enough custom roles
// that the contract's default page of 50 is exercised by the real client
// request. Cursors are the offset of the next page.
const DEFAULT_PAGE_SIZE = 50;
const MAX_PAGE_SIZE = 100;
const MAX_CURSOR_LENGTH = 86;
const MAX_MEDIA_SERVER_CURSOR_LENGTH = 400;
const MAX_INT64 = 9_223_372_036_854_775_807n;
const CUSTOM_ROLE_COUNT = 49;

function customRole(index: number): Role {
  const ordinal = String(index).padStart(2, "0");
  return {
    id: `8e1c2f7a-0000-4000-8000-0000000001${ordinal}`,
    name: `custom-${ordinal}`,
    description: `Custom role ${ordinal}.`,
    built_in: false,
    created_at: "2026-09-10T08:30:00Z",
    permissions: ["requests.read.own"],
  };
}

// Ordered by name, as the server orders them.
export const mockRoles: readonly Role[] = [
  {
    id: "8e1c2f7a-0000-4000-8000-000000000001",
    name: "admin",
    description: "Full access to every part of Bloom.",
    built_in: true,
    created_at: "2026-09-01T12:00:00Z",
    permissions: [...allPermissions],
  },
  ...Array.from({ length: CUSTOM_ROLE_COUNT }, (_, index) =>
    customRole(index + 1),
  ),
  {
    id: "8e1c2f7a-0000-4000-8000-000000000002",
    name: "member",
    description: "Request media and see their own statistics.",
    built_in: true,
    created_at: "2026-09-01T12:00:00Z",
    permissions: ["requests.create", "requests.read.own", "stats.read.own"],
  },
  {
    id: "8e1c2f7a-0000-4000-8000-000000000003",
    name: "reviewer",
    description: "Approve requests.",
    built_in: false,
    created_at: "2026-09-10T08:30:00Z",
    permissions: ["requests.approve", "requests.read.own"],
  },
];

// Credentials the mock backend accepts. Anything else is a 401, and the
// username "locked" is always rate limited so that UI path is testable.
export const mockCredentials = { username: "admin", password: "correct horse" };
const RATE_LIMITED_USERNAME = "locked";
const RATE_LIMIT_RETRY_AFTER_SECONDS = 30;

// One process-wide mock session so `/me` reflects an earlier `/login`. It is a
// stand-in for the cookie the real backend sets; tests reset it between cases.
// It cannot prove cookie or CSRF behaviour, which the backend suite covers.
let signedIn = false;
// What the signed-in mock account may do; tests narrow it to exercise the
// permission gates.
let granted: readonly KnownPermission[] = allPermissions;

// Sign-in methods the mock server advertises. Local only by default; a test
// enables single sign-on with `setMockProviders`.
export const localProvider = { id: "local", display_name: "Password" } as const;
export const oidcProvider = {
  id: "oidc",
  display_name: "Homelab SSO",
} as const;
let providers: readonly { id: "local" | "oidc"; display_name: string }[] = [
  localProvider,
];

export function setMockProviders(
  next: readonly { id: "local" | "oidc"; display_name: string }[],
): void {
  providers = next;
}

export function resetMockSession(): void {
  signedIn = false;
  granted = allPermissions;
  providers = [localProvider];
  resetMockSignIn();
  resetMockExclusions();
  resetMockDeletedWatches();
  resetMockNotificationPreferences();
  resetMockContact();
  resetMockReports();
  resetMockIndexers();
  resetMockDownloadClients();
  resetMockDownloads();
  resetMockReleases();
}

export function setMockPermissions(next: readonly KnownPermission[]): void {
  granted = next;
}

function currentSession(): Session {
  return { ...mockSession, permissions: [...granted] };
}

export function signInMockSession(): void {
  signedIn = true;
}

// `ErrorCode` from api/openapi.yaml: the only codes the mock may answer.
export const errorCodeSchema = z.enum([
  "not_found",
  "already_exists",
  "title_already_available",
  "invalid_argument",
  "unavailable",
  "internal",
  "invalid_credentials",
  "unauthorized",
  "validation_failed",
  "rate_limited",
  "csrf_rejected",
  "unsupported_media_type",
  "method_not_allowed",
  "forbidden",
  "media_server_failure",
  "username_unavailable",
  "metadata_not_configured",
  "metadata_provider_failure",
  "request_quota_exceeded",
  "request_profile_in_use",
  "invalid_request_transition",
  "download_manager_failure",
  "download_manager_not_found",
  "download_manager_in_use",
  "import_in_progress",
  "session_ended",
  "session_not_controllable",
  "conflict",
  "notification_channel_failure",
  "title_subscription_limit_exceeded",
  "email_not_configured",
  "problem_already_reported",
  "problem_report_limit_exceeded",
  "problem_report_comments_full",
  "media_server_has_invites",
  "media_user_not_linked",
  "media_user_administrator",
  "media_user_unsupported",
  "media_user_expiry_leased",
  "media_user_libraries_blocked",
  "invite_provisioning_failure_leased",
  "account_conflict",
  "media_user_unlinked",
  "provisioning_disabled",
  "permission_not_held",
  "last_role_administrator",
  "own_account",
  "role_built_in",
  "role_in_use",
  "role_limit",
  "role_managed_externally",
  "account_has_history",
  "no_local_password",
  "last_sign_in_method",
  "recent_sign_in_required",
  "api_key_limit",
]);

export type ErrorCode = z.output<typeof errorCodeSchema>;

export function envelope(
  status: number,
  code: ErrorCode,
  message: string,
  headers: HeadersInit = {},
  reason?: ProbeFailureReason,
) {
  return HttpResponse.json(
    {
      code,
      message,
      request_id: "req-mock",
      ...(reason === undefined ? {} : { reason }),
    },
    { status, headers },
  );
}

// The client promises to ask for JSON on every request. Every JSON handler,
// default or test override, goes through this wrapper so a regression in the
// fetch boundary fails the test directly rather than as a server answer.
export function jsonApi(resolver: HttpResponseResolver): HttpResponseResolver {
  return (info) => {
    const accept = info.request.headers.get("accept");
    if (accept?.includes("application/json") !== true) {
      throw new Error("mock server: the request did not ask for JSON");
    }
    return resolver(info);
  };
}

function sendsJson(request: Request): boolean {
  return (
    request.headers.get("content-type")?.includes("application/json") === true
  );
}

// Cursors are the offset of the next page; page_size is decimal digits only,
// as the server's integer parser reads them: no sign, exponent, radix prefix,
// fraction, or whitespace; leading zeros are fine and nothing beyond a signed
// 64-bit integer. Values above the maximum page are clamped.
function pageQuerySchema(maxCursorLength: number) {
  return z.object({
    cursor: z
      .string()
      .min(1)
      .max(maxCursorLength)
      .regex(/^offset:\d{1,3}$/)
      .optional(),
    page_size: z
      .string()
      .regex(/^[0-9]+$/)
      .refine(
        (digits) => /^[0-9]+$/.test(digits) && BigInt(digits) <= MAX_INT64,
      )
      .transform((digits) => Math.min(Number(digits), MAX_PAGE_SIZE))
      .pipe(z.number().int().min(1))
      .optional(),
  });
}

const rolesQuerySchema = pageQuerySchema(MAX_CURSOR_LENGTH);
const mediaServersQuerySchema = pageQuerySchema(MAX_MEDIA_SERVER_CURSOR_LENGTH);

// The parameters the server reads, each at most once as the server requires;
// unknown parameters are ignored, as the server ignores them.
function singleValues(
  params: URLSearchParams,
): Record<string, string> | undefined {
  const values: Record<string, string> = {};
  for (const name of ["cursor", "page_size"]) {
    const all = params.getAll(name);
    if (all.length > 1) {
      return undefined;
    }
    if (all[0] !== undefined) {
      values[name] = all[0];
    }
  }
  return values;
}

function pagedItems(
  url: URL,
  schema: ReturnType<typeof pageQuerySchema>,
  items: readonly unknown[],
) {
  const raw = singleValues(url.searchParams);
  const query = schema.safeParse(raw);
  if (raw === undefined || !query.success) {
    return envelope(422, "validation_failed", "invalid cursor or page_size");
  }
  const offset =
    query.data.cursor === undefined
      ? 0
      : Number(query.data.cursor.slice("offset:".length));
  const size = query.data.page_size ?? DEFAULT_PAGE_SIZE;
  const next = offset + size;
  return HttpResponse.json({
    items: items.slice(offset, next),
    next_cursor: next < items.length ? `offset:${String(next)}` : "",
  });
}

function rolesPage(url: URL) {
  return pagedItems(url, rolesQuerySchema, authority.roles());
}

// Role request quotas: custom-01 starts with one, nothing else does.
export const QUOTA_ROLE_ID = "8e1c2f7a-0000-4000-8000-000000000101";
const mockRoleQuotas: readonly RequestQuota[] = [
  {
    scope_id: QUOTA_ROLE_ID,
    movie_limit: 2,
    movie_period_days: 30,
    season_limit: 4,
    season_period_days: 30,
  },
];
let roleQuotas = new Map(
  mockRoleQuotas.map((quota) => [quota.scope_id, quota]),
);

export function resetMockRoleQuotas(): void {
  roleQuotas = new Map(mockRoleQuotas.map((quota) => [quota.scope_id, quota]));
}

function roleQuotaDenial(id: string | readonly string[] | undefined) {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("admin.roles")) {
    return envelope(403, "forbidden", "missing permission admin.roles");
  }
  if (typeof id !== "string" || !z.uuid().safeParse(id).success) {
    return envelope(404, "not_found", "role not found");
  }
  if (!authority.roles().some((role) => role.id === id)) {
    return envelope(404, "not_found", "role not found");
  }
  return undefined;
}

async function setRoleQuota(id: string, request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = requestQuotaInputSchema.safeParse(await request.json());
  if (!input.success) {
    return envelope(422, "validation_failed", "invalid quota");
  }
  const quota: RequestQuota = { scope_id: id, ...input.data };
  roleQuotas.set(id, quota);
  return HttpResponse.json(quota);
}

const roleQuotaHandlers = [
  http.get(
    "*/api/v1/roles/:id/request-quota",
    jsonApi(({ params }) => {
      const denied = roleQuotaDenial(params.id);
      if (denied !== undefined) {
        return denied;
      }
      const quota = roleQuotas.get(String(params.id));
      return quota === undefined
        ? envelope(404, "not_found", "no quota")
        : HttpResponse.json(quota);
    }),
  ),
  http.put(
    "*/api/v1/roles/:id/request-quota",
    jsonApi(
      async ({ params, request }) =>
        roleQuotaDenial(params.id) ??
        (await setRoleQuota(String(params.id), request)),
    ),
  ),
  http.delete(
    "*/api/v1/roles/:id/request-quota",
    jsonApi(({ params }) => {
      const denied = roleQuotaDenial(params.id);
      if (denied !== undefined) {
        return denied;
      }
      if (!roleQuotas.delete(String(params.id))) {
        return envelope(404, "not_found", "no quota");
      }
      return new HttpResponse(null, { status: 204 });
    }),
  ),
];

// Media servers the mock server starts with, ordered by name as the server
// orders them. Registration and removal change the working copy only.
export const UNREACHABLE_MEDIA_SERVER_HOST = "unreachable.example";
export const BUSY_MEDIA_SERVER_HOST = "busy.example";
export const mockServerInfo = {
  name: "Mock Jellyfin",
  version: "10.10.7",
  id: "mock-server-id",
} as const;

export const mockMediaServers: readonly MediaServer[] = [
  {
    id: "3d7f1a2b-0000-4000-8000-000000000001",
    kind: "jellyfin",
    name: "Cabin",
    base_url: "http://10.0.0.5:8096",
    allow_insecure: true,
    public_url: "",
    created_at: "2026-09-12T10:00:00Z",
    updated_at: "2026-09-12T10:00:00Z",
    capabilities: {
      create_user_with_password: true,
      set_password: true,
      quick_connect_approval: false,
      provider_id_lookup: false,
      control_sessions: true,
      manage_users: true,
    },
  },
  {
    id: "3d7f1a2b-0000-4000-8000-000000000002",
    kind: "jellyfin",
    name: "Living room",
    base_url: "https://jellyfin.example",
    allow_insecure: false,
    public_url: "https://watch.example",
    created_at: "2026-09-01T08:00:00Z",
    updated_at: "2026-09-01T08:00:00Z",
    capabilities: {
      create_user_with_password: true,
      set_password: true,
      quick_connect_approval: true,
      provider_id_lookup: true,
      control_sessions: true,
      manage_users: true,
    },
  },
];

let mediaServers: MediaServer[] = [...mockMediaServers];
let registeredCount = 0;

export function resetMockMediaServers(): void {
  mediaServers = [...mockMediaServers];
  registeredCount = 0;
}

function transportMismatch(input: RegisterMediaServerRequest): boolean {
  return input.base_url.startsWith("http://") !== input.allow_insecure;
}

function registerMockMediaServer(
  input: RegisterMediaServerRequest,
): MediaServer {
  registeredCount += 1;
  const ordinal = String(registeredCount).padStart(2, "0");
  const server: MediaServer = {
    id: `3d7f1a2b-0000-4000-8000-0000000001${ordinal}`,
    kind: input.kind,
    name: input.name,
    base_url: input.base_url.replace(/\/+$/u, ""),
    allow_insecure: input.allow_insecure,
    public_url: "",
    created_at: "2026-09-23T12:00:00Z",
    updated_at: "2026-09-23T12:00:00Z",
    capabilities: {
      create_user_with_password: true,
      set_password: true,
      quick_connect_approval: true,
      provider_id_lookup: false,
      control_sessions: true,
      manage_users: true,
    },
  };
  mediaServers = [...mediaServers, server].sort((a, b) =>
    a.name.localeCompare(b.name, "en"),
  );
  return server;
}

function mediaServerDenial() {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("admin.settings")) {
    return envelope(403, "forbidden", "missing permission admin.settings");
  }
  return undefined;
}

async function registerMediaServer(request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = registerMediaServerRequestSchema.safeParse(
    await request.json(),
  );
  if (!input.success || transportMismatch(input.data)) {
    return envelope(422, "validation_failed", "invalid media server");
  }
  const host = new URL(input.data.base_url).hostname;
  const name = input.data.name.toLowerCase();
  if (mediaServers.some((server) => server.name.toLowerCase() === name)) {
    return envelope(409, "already_exists", "a media server uses that name");
  }
  if (host === UNREACHABLE_MEDIA_SERVER_HOST) {
    return envelope(
      502,
      "media_server_failure",
      "media server probe failed",
      {
        "Retry-After": "5",
      },
      "unreachable",
    );
  }
  if (host === BUSY_MEDIA_SERVER_HOST) {
    return envelope(503, "unavailable", "media server busy", {
      "Retry-After": "2",
    });
  }
  const server = registerMockMediaServer(input.data);
  return HttpResponse.json({ server, info: mockServerInfo }, { status: 201 });
}

async function setPublicUrl(id: unknown, request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = z
    .strictObject({ public_url: publicUrlSchema })
    .safeParse(await request.json());
  if (!input.success) {
    return envelope(422, "validation_failed", "invalid public_url");
  }
  const existing = mediaServers.find((server) => server.id === id);
  if (existing === undefined) {
    return envelope(404, "not_found", "media server not found");
  }
  const updated = { ...existing, public_url: input.data.public_url };
  mediaServers = mediaServers.map((server) =>
    server.id === id ? updated : server,
  );
  return HttpResponse.json(updated);
}

function removeMediaServer(id: string | readonly string[] | undefined) {
  if (typeof id !== "string" || !z.uuid().safeParse(id).success) {
    return envelope(422, "validation_failed", "invalid id");
  }
  const index = mediaServers.findIndex((server) => server.id === id);
  if (index === -1) {
    return envelope(404, "not_found", "media server not found");
  }
  mediaServers = mediaServers.filter((server) => server.id !== id);
  return new HttpResponse(null, { status: 204 });
}

// Invites the mock server starts with, newest first as the server orders
// them. Codes are plaintext here only so tests can follow a link; the real
// server keeps digests.
const MAX_INVITE_CURSOR_LENGTH = 128;
const INVITE_RETRY_AFTER_SECONDS = 30;
export const VALID_INVITE_CODE = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
export const REVOKED_INVITE_CODE = "ABCDEFGHIJKLMNOPQRSTUVWXY2";
export const RATE_LIMITED_INVITE_CODE = "ABCDEFGHIJKLMNOPQRSTUVWXY3";
export const TAKEN_INVITE_USERNAME = "taken";
export const mockInviteRules = {
  username_rule:
    "1 to 64 characters: letters, digits, spaces, and - _ . ' @ + are allowed.",
  password_rule:
    "15 to 1024 characters. Common passwords and passwords used before are refused.",
} as const;

export const mockInvites: readonly Invite[] = [
  {
    id: "6a1b2c3d-0000-4000-8000-000000000001",
    media_server_id: "3d7f1a2b-0000-4000-8000-000000000001",
    label: "Family",
    expires_at: "2026-12-31T00:00:00Z",
    max_uses: 5,
    use_count: 1,
    library_ids: [],
    status: "active",
    created_at: "2026-09-20T09:00:00Z",
  },
  {
    id: "6a1b2c3d-0000-4000-8000-000000000002",
    media_server_id: "3d7f1a2b-0000-4000-8000-000000000002",
    label: "Old link",
    use_count: 2,
    library_ids: ["f137a2dd21bbc1b99aa5c0f6bf02a805"],
    account_duration_days: 30,
    allow_downloads: false,
    allow_live_tv: true,
    max_active_sessions: 2,
    remote_bitrate_limit: 0,
    status: "revoked",
    created_at: "2026-09-01T09:00:00Z",
  },
];

// None by default, as on a healthy installation.
let provisioningFailures: readonly ProvisioningFailure[] = [];

export function setMockProvisioningFailures(
  next: readonly ProvisioningFailure[],
): void {
  provisioningFailures = next;
}

let invites: Invite[] = [...mockInvites];
let inviteIdsByCode = new Map<string, string>();
let createdInvites = 0;

export function resetMockInvites(): void {
  invites = [...mockInvites];
  inviteIdsByCode = new Map([
    [VALID_INVITE_CODE, "6a1b2c3d-0000-4000-8000-000000000001"],
    [REVOKED_INVITE_CODE, "6a1b2c3d-0000-4000-8000-000000000002"],
  ]);
  createdInvites = 0;
  provisioningFailures = [];
}
resetMockInvites();

const invitesQuerySchema = pageQuerySchema(MAX_INVITE_CURSOR_LENGTH);

function inviteDenial() {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("users.invite")) {
    return envelope(403, "forbidden", "missing permission users.invite");
  }
  return undefined;
}

function newestFirst(items: readonly Invite[]): Invite[] {
  return [...items].sort((a, b) => b.created_at.localeCompare(a.created_at));
}

function mediaServerById(id: string): MediaServer | undefined {
  return mediaServers.find((server) => server.id === id);
}

// The nth created invite gets a fixed, valid code so tests can follow it.
function nextInviteCode(): string {
  return `ABCDEFGHIJKLMNOPQRSTUVWXA${String.fromCharCode(65 + createdInvites)}`;
}

function pickGrants(input: CreateInviteRequest) {
  const {
    account_duration_days,
    allow_downloads,
    allow_live_tv,
    max_active_sessions,
    remote_bitrate_limit,
  } = input;
  return JSON.parse(
    JSON.stringify({
      account_duration_days,
      allow_downloads,
      allow_live_tv,
      max_active_sessions,
      remote_bitrate_limit,
    }),
  ) as Partial<Invite>;
}

function createMockInvite(input: CreateInviteRequest): Invite {
  createdInvites += 1;
  const ordinal = String(createdInvites).padStart(2, "0");
  const invite: Invite = {
    id: `6a1b2c3d-0000-4000-8000-0000000001${ordinal}`,
    media_server_id: input.media_server_id,
    label: input.label,
    use_count: 0,
    library_ids: input.library_ids ?? [],
    status: "active",
    created_at: `2026-09-24T12:${ordinal}:00Z`,
    ...pickGrants(input),
  };
  if (input.expires_at !== undefined) {
    invite.expires_at = input.expires_at;
  }
  if (input.max_uses !== undefined) {
    invite.max_uses = input.max_uses;
  }
  invites = [invite, ...invites];
  return invite;
}

function upstreamFailure(server: MediaServer) {
  const host = new URL(server.base_url).hostname;
  if (host === UNREACHABLE_MEDIA_SERVER_HOST) {
    return envelope(
      502,
      "media_server_failure",
      "media server failed",
      {
        "Retry-After": "5",
      },
      "unreachable",
    );
  }
  if (host === BUSY_MEDIA_SERVER_HOST) {
    return envelope(503, "unavailable", "media server busy", {
      "Retry-After": "2",
    });
  }
  return undefined;
}

async function createInvite(request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = createInviteRequestSchema.safeParse(await request.json());
  if (!input.success) {
    return envelope(422, "validation_failed", "invalid invite");
  }
  const server = mediaServerById(input.data.media_server_id);
  if (server === undefined) {
    return envelope(404, "not_found", "media server not found");
  }
  const failure = upstreamFailure(server);
  if (failure !== undefined) {
    return failure;
  }
  const code = nextInviteCode();
  const invite = createMockInvite(input.data);
  inviteIdsByCode.set(code, invite.id);
  return HttpResponse.json(
    { invite, code, accept_path: `/invite/${code}` },
    { status: 201 },
  );
}

function inviteById(id: string | readonly string[] | undefined) {
  if (typeof id !== "string" || !z.uuid().safeParse(id).success) {
    return { response: envelope(422, "validation_failed", "invalid id") };
  }
  const invite = invites.find((candidate) => candidate.id === id);
  if (invite === undefined) {
    return { response: envelope(404, "not_found", "invite not found") };
  }
  return { invite };
}

function revokeInvite(id: string | readonly string[] | undefined) {
  const found = inviteById(id);
  if (found.response !== undefined) {
    return found.response;
  }
  invites = invites.map((invite) =>
    invite.id === found.invite.id ? { ...invite, status: "revoked" } : invite,
  );
  return new HttpResponse(null, { status: 204 });
}

// The public answer for a code: the active invite it names, or one opaque
// 404 for a code that is malformed, unknown, expired, used up, or revoked.
function activeInviteForCode(code: string | readonly string[] | undefined) {
  if (typeof code !== "string" || !INVITE_CODE_PATTERN.test(code)) {
    return { response: envelope(404, "not_found", "invite not available") };
  }
  if (code === RATE_LIMITED_INVITE_CODE) {
    return {
      response: envelope(429, "rate_limited", "too many attempts", {
        "Retry-After": String(INVITE_RETRY_AFTER_SECONDS),
      }),
    };
  }
  const id = inviteIdsByCode.get(code);
  const invite = invites.find((candidate) => candidate.id === id);
  const server =
    invite === undefined ? undefined : mediaServerById(invite.media_server_id);
  if (invite?.status !== "active" || server === undefined) {
    return { response: envelope(404, "not_found", "invite not available") };
  }
  return { invite, server };
}

function previewInvite(code: string | readonly string[] | undefined) {
  const found = activeInviteForCode(code);
  if (found.response !== undefined) {
    return found.response;
  }
  return HttpResponse.json({
    media_server_name: found.server.name,
    ...mockInviteRules,
  });
}

async function acceptInvite(
  code: string | readonly string[] | undefined,
  request: Request,
) {
  const found = activeInviteForCode(code);
  if (found.response !== undefined) {
    return found.response;
  }
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = acceptInviteRequestSchema.safeParse(await request.json());
  if (!input.success) {
    return envelope(422, "validation_failed", "invalid account details");
  }
  if (input.data.username.toLowerCase() === TAKEN_INVITE_USERNAME) {
    return envelope(409, "username_unavailable", "username taken");
  }
  const failure = upstreamFailure(found.server);
  if (failure !== undefined) {
    return failure;
  }
  const useCount = found.invite.use_count + 1;
  const exhausted =
    found.invite.max_uses !== undefined && useCount >= found.invite.max_uses;
  invites = invites.map((invite) =>
    invite.id === found.invite.id
      ? {
          ...invite,
          use_count: useCount,
          status: exhausted ? "exhausted" : "active",
        }
      : invite,
  );
  return HttpResponse.json(
    {
      media_server_name: found.server.name,
      username: input.data.username,
      ...(found.server.public_url === ""
        ? {}
        : { media_server_url: found.server.public_url }),
      ...(signedIn ? undefined : mediaSignInForNewUsers(found.server.id)),
      ...signupHelpForGuests(found.server.id),
    },
    { status: 201 },
  );
}

// Watches the mock server reports: two playing now and a short history.
const MAX_PLAYBACK_CURSOR_LENGTH = 256;
const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const LIVING_ROOM = "3d7f1a2b-0000-4000-8000-000000000002";

function watch(patch: Partial<Watch> & Pick<Watch, "id">): Watch {
  return {
    media_server_id: CABIN,
    media_server_name: "Cabin",
    media_user_id: "u-alice",
    username: "alice",
    device_id: "d-tv",
    device_name: "Living room TV",
    client: "Jellyfin Web",
    item_id: "i-1",
    item_name: "Pilot",
    item_type: "Episode",
    series_id: "s-fringe",
    series_name: "Fringe",
    library_id: "lib-shows",
    library_name: "Shows",
    source: "poll",
    season_number: 1,
    episode_number: 1,
    position_ms: 754_000,
    runtime_ms: 2_700_000,
    paused: false,
    play_method: "direct_play",
    active_seconds: 754,
    started_at: "2026-09-24T19:00:00Z",
    stream: directStream,
    ...patch,
  };
}

const directStream: StreamDetails = {
  container: "mkv",
  video_codec: "h264",
  audio_codec: "aac",
  bitrate: 8_200_000,
  width: 1920,
  height: 1080,
  framerate: 23.98,
  audio_channels: 6,
  is_video_direct: true,
  is_audio_direct: true,
  transcode_reasons: [],
};

export const transcodeStream: StreamDetails = {
  container: "ts",
  video_codec: "h264",
  audio_codec: "aac",
  bitrate: 4_000_000,
  width: 1280,
  height: 720,
  framerate: 23.98,
  audio_channels: 2,
  is_video_direct: false,
  is_audio_direct: false,
  transcode_reasons: ["ContainerNotSupported", "AudioCodecNotSupported"],
};

// The sample series of the first now-playing watch: direct play that turned
// into a transcode mid-way; other known watches have one sample.
export const WATCH_WITH_SERIES = "7b2c3d4e-0000-4000-8000-000000000001";

function watchPositions(id: string): readonly PlaybackPosition[] | undefined {
  const known = [...mockNowPlaying, ...mockPlaybackHistory].find(
    (candidate) => candidate.id === id,
  );
  if (known === undefined) {
    return undefined;
  }
  const latest: PlaybackPosition = {
    observed_at: "2026-09-24T19:12:34Z",
    position_ms: known.position_ms,
    paused: known.paused,
    play_method: known.play_method,
    ...(known.stream === undefined ? {} : { stream: known.stream }),
  };
  if (id !== WATCH_WITH_SERIES) {
    return [latest];
  }
  return [
    { ...latest, play_method: "transcode", stream: transcodeStream },
    {
      observed_at: "2026-09-24T19:05:00Z",
      position_ms: 300_000,
      paused: false,
      play_method: "direct_play",
      stream: directStream,
    },
  ];
}

export const mockNowPlaying: readonly Watch[] = [
  watch({ id: "7b2c3d4e-0000-4000-8000-000000000001" }),
  watch({
    id: "7b2c3d4e-0000-4000-8000-000000000002",
    media_server_id: LIVING_ROOM,
    media_server_name: "Living room",
    media_user_id: "u-bob",
    username: "bob",
    device_id: "d-phone",
    device_name: "Pixel",
    client: "Findroid",
    item_id: "i-2",
    item_name: "Heat",
    runtime_ms: 10_200_000,
    item_type: "Movie",
    series_name: "",
    season_number: null,
    episode_number: null,
    position_ms: 5_400_000,
    paused: true,
    play_method: "transcode",
    stream: transcodeStream,
    active_seconds: 3_610,
    started_at: "2026-09-24T18:00:00Z",
  }),
];

export const mockPlaybackHistory: readonly HistoryWatch[] = [
  {
    ...watch({
      id: "7b2c3d4e-0000-4000-8000-000000000011",
      item_id: "i-3",
      item_name: "The Arrival",
      season_number: 1,
      episode_number: 4,
      position_ms: 2_640_000,
      active_seconds: 2_580,
      started_at: "2026-09-23T21:00:00Z",
    }),
    ended_at: "2026-09-23T21:44:00Z",
  },
  {
    ...watch({
      id: "7b2c3d4e-0000-4000-8000-000000000012",
      media_server_id: LIVING_ROOM,
      media_server_name: "Living room",
      media_user_id: "u-bob",
      username: "bob",
      device_id: "d-phone",
      device_name: "Pixel",
      client: "Findroid",
      item_id: "i-4",
      item_name: "Ronin",
      item_type: "Movie",
      series_name: "",
      season_number: null,
      episode_number: null,
      position_ms: 7_300_000,
      play_method: "direct_stream",
      active_seconds: 7_250,
      started_at: "2026-09-22T20:00:00Z",
    }),
    ended_at: "2026-09-22T22:02:00Z",
  },
];

const playbackHistoryQuerySchema = pageQuerySchema(MAX_PLAYBACK_CURSOR_LENGTH);

function playbackDenial() {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("stats.read.all")) {
    return envelope(403, "forbidden", "missing permission stats.read.all");
  }
  return undefined;
}

// A page over a fixed list. The server's cursor encodes the last row's sort
// keys; the mock's is an offset, like every other mock page here, which is
// equivalent over a fixed list.
function keysetPage(url: URL, items: readonly unknown[], extra: object = {}) {
  const rawLimit = url.searchParams.get("limit");
  const limit = rawLimit === null ? 50 : Number(rawLimit);
  if (!Number.isInteger(limit) || limit < 1 || limit > 100) {
    return envelope(422, "validation_failed", "invalid limit");
  }
  const cursor = url.searchParams.get("cursor");
  const offset = cursor === null ? 0 : Number(cursor.replace("offset:", ""));
  if (!Number.isInteger(offset) || offset < 0) {
    return envelope(422, "validation_failed", "invalid cursor");
  }
  const next = offset + limit;
  return HttpResponse.json({
    items: items.slice(offset, next),
    limit,
    next_cursor: next < items.length ? `offset:${String(next)}` : "",
    ...extra,
  });
}

// Activity: open and finished watches together, filtered the way the
// server filters them; the mock answers only the filters the page sends.
function playbackActivity(url: URL) {
  const params = url.searchParams;
  const serverId = params.get("media_server_id");
  if (serverId !== null && !z.uuid().safeParse(serverId).success) {
    return envelope(422, "validation_failed", "invalid media_server_id");
  }
  const q = params.get("q")?.toLowerCase();
  const method = params.get("play_method");
  const source = params.get("source");
  const reason = params.get("transcode_reason");
  const matches = (name: string, value: string | undefined): boolean => {
    const wanted = params.get(name);
    return wanted === null || wanted === value;
  };
  const after = params.get("started_after");
  const before = params.get("started_before");
  const items = [...mockNowPlaying, ...mockPlaybackHistory]
    .filter(
      (w) =>
        !deletedWatches.has(w.id) &&
        (serverId === null || w.media_server_id === serverId) &&
        (q === undefined ||
          w.item_name.toLowerCase().includes(q) ||
          w.series_name.toLowerCase().includes(q)) &&
        (method === null || w.play_method === method) &&
        (source === null || w.source === source) &&
        matches("media_user_id", w.media_user_id) &&
        matches("library_id", w.library_id) &&
        matches("item_type", w.item_type) &&
        matches("client", w.client) &&
        matches("device_id", w.device_id) &&
        matches("import_source", w.import_source) &&
        (reason === null ||
          (w.stream?.transcode_reasons ?? []).includes(reason)) &&
        (after === null || w.started_at >= after) &&
        (before === null || w.started_at < before),
    )
    .sort((a, b) => b.started_at.localeCompare(a.started_at));
  return keysetPage(url, items);
}

// Timeline: one person's history folded by item; the gap is echoed back.
function playbackTimeline(url: URL, serverId: string, userId: string) {
  const gap = Number(url.searchParams.get("gap_seconds") ?? "21600");
  if (!Number.isInteger(gap) || gap < 1 || gap > 604_800) {
    return envelope(422, "validation_failed", "invalid gap_seconds");
  }
  // Open and finished watches together, newest first; consecutive plays of
  // the same item closer than the gap fold into one sitting, as the server
  // folds them.
  const own = [...mockNowPlaying, ...mockPlaybackHistory]
    .filter((w) => w.media_server_id === serverId && w.media_user_id === userId)
    .sort((a, b) => b.started_at.localeCompare(a.started_at));
  const items: TimelineEntry[] = [];
  for (const w of own) {
    // The server folds on consecutive start times, newest first.
    const last = items.at(-1);
    if (
      last?.item_id === w.item_id &&
      Date.parse(last.first_started_at) - Date.parse(w.started_at) <= gap * 1000
    ) {
      last.first_started_at = w.started_at;
      last.play_count += 1;
      last.active_seconds += w.active_seconds;
      continue;
    }
    items.push({
      media_server_id: w.media_server_id,
      media_user_id: w.media_user_id,
      username: w.username,
      item_id: w.item_id,
      item_name: w.item_name,
      item_type: w.item_type,
      series_id: w.series_id,
      series_name: w.series_name,
      library_id: w.library_id,
      library_name: w.library_name,
      first_started_at: w.started_at,
      ...(w.ended_at === undefined ? {} : { last_ended_at: w.ended_at }),
      play_count: 1,
      active_seconds: w.active_seconds,
    });
  }
  return keysetPage(url, items, { gap_seconds: gap });
}

// Exclusions: one working copy per server, empty until saved.
let exclusionsByServer = new Map<
  string,
  { excluded_media_user_ids: string[]; excluded_library_ids: string[] }
>();

export function resetMockExclusions(): void {
  exclusionsByServer = new Map();
}

function exclusionsFor(serverId: string) {
  return (
    exclusionsByServer.get(serverId) ?? {
      excluded_media_user_ids: [],
      excluded_library_ids: [],
    }
  );
}

function playbackHistory(url: URL) {
  const serverIds = url.searchParams.getAll("media_server_id");
  if (serverIds.length > 1) {
    return envelope(422, "validation_failed", "repeated media_server_id");
  }
  const serverId = serverIds[0];
  if (serverId !== undefined && !z.uuid().safeParse(serverId).success) {
    return envelope(422, "validation_failed", "invalid media_server_id");
  }
  const items =
    serverId === undefined
      ? mockPlaybackHistory
      : mockPlaybackHistory.filter((w) => w.media_server_id === serverId);
  return pagedItems(
    url,
    playbackHistoryQuerySchema,
    items.filter((w) => !deletedWatches.has(w.id)),
  );
}

// Requests: profiles, the TMDB key's presence, and the requests themselves.
// Decisions change the working copy only; the key is never kept, only the
// fact that one was stored.
const MAX_PROFILE_CURSOR_LENGTH = 100;
const MAX_REQUEST_CURSOR_LENGTH = 140;
export const REQUESTER_ALICE = "0b6c3d2e-1111-4a2b-9c3d-000000000002";
export const REQUESTER_BOB = "0b6c3d2e-1111-4a2b-9c3d-000000000003";
export const PROFILE_MOVIES = "9c1d2e3f-0000-4000-8000-000000000001";
export const PROFILE_SERIES = "9c1d2e3f-0000-4000-8000-000000000002";
export const INVALID_TMDB_KEY = "rejected-key";
export const PROCESSING_REQUEST_ID = "5e4d3c2b-0000-4000-8000-000000000005";
export const FAILED_REQUEST_ID = "5e4d3c2b-0000-4000-8000-000000000006";

export const mockRequestProfiles: readonly RequestProfile[] = [
  {
    id: PROFILE_MOVIES,
    name: "Movies HD",
    kinds: ["movie"],
    download_manager_kind: "radarr",
    download_manager_instance: "radarr-main",
    quality_profile: "HD-1080p",
    root_folder: "/data/movies",
    tags: ["bloom"],
    separate_copy: false,
    anime: false,
    created_at: "2026-09-15T10:00:00Z",
    updated_at: "2026-09-15T10:00:00Z",
  },
  {
    id: PROFILE_SERIES,
    name: "Series",
    kinds: ["series"],
    download_manager_kind: "sonarr",
    download_manager_instance: "sonarr-main",
    quality_profile: "Any",
    root_folder: "/data/tv",
    tags: [],
    separate_copy: false,
    anime: false,
    created_at: "2026-09-16T10:00:00Z",
    updated_at: "2026-09-16T10:00:00Z",
  },
];

function mediaRequest(overrides: Partial<MediaRequest>): MediaRequest {
  return {
    id: "5e4d3c2b-0000-4000-8000-000000000000",
    kind: "movie",
    provider: "tmdb",
    provider_id: "949",
    title: "Heat",
    year: 1995,
    poster_path: "/heat.jpg",
    requester_account_id: REQUESTER_ALICE,
    requester_username: "alice",
    profile_id: PROFILE_MOVIES,
    status: "pending",
    seasons: [],
    decision_reason: "",
    failure_reason: "",
    download_manager_id: "",
    download_manager_item_id: "",
    dispatch_quality_profile: "",
    dispatch_root_folder: "",
    dispatch_tags: [],
    decided_by_account_id: "",
    created_at: "2026-09-22T09:00:00Z",
    updated_at: "2026-09-22T09:00:00Z",
    ...overrides,
  };
}

// Newest first, as the server orders them.
export const mockRequests: readonly MediaRequest[] = [
  mediaRequest({
    id: "5e4d3c2b-0000-4000-8000-000000000001",
    kind: "series",
    provider_id: "1396",
    title: "The Arrival",
    year: 2021,
    poster_path: "/arrival.jpg",
    requester_account_id: REQUESTER_BOB,
    requester_username: "bob",
    profile_id: PROFILE_SERIES,
    seasons: [
      { number: 1, status: "pending" },
      { number: 2, status: "pending" },
    ],
    created_at: "2026-09-23T08:00:00Z",
    updated_at: "2026-09-23T08:00:00Z",
  }),
  mediaRequest({ id: "5e4d3c2b-0000-4000-8000-000000000002" }),
  mediaRequest({
    id: "5e4d3c2b-0000-4000-8000-000000000003",
    provider_id: "1124",
    title: "The Prestige",
    year: 2006,
    poster_path: "",
    requester_account_id: mockAccount.id,
    requester_username: "admin",
    status: "declined",
    decision_reason: "Already on the shelf.",
    decided_by_account_id: mockAccount.id,
    decided_at: "2026-09-21T12:00:00Z",
    created_at: "2026-09-20T09:00:00Z",
    updated_at: "2026-09-21T12:00:00Z",
  }),
  mediaRequest({
    id: PROCESSING_REQUEST_ID,
    provider_id: "603",
    title: "The Matrix",
    year: 1999,
    poster_path: "",
    requester_account_id: mockAccount.id,
    requester_username: "admin",
    status: "processing",
    download_manager_id: "7d8e9f0a-0000-4000-8000-000000000001",
    download_manager_item_id: "radarr:42",
    dispatch_quality_profile: "HD-1080p",
    dispatch_root_folder: "/data/movies",
    dispatch_tags: ["bloom"],
    decided_by_account_id: mockAccount.id,
    decided_at: "2026-09-21T15:00:00Z",
    created_at: "2026-09-21T14:00:00Z",
    updated_at: "2026-09-21T15:00:00Z",
  }),
  mediaRequest({
    id: FAILED_REQUEST_ID,
    provider_id: "680",
    title: "Pulp Fiction",
    year: 1994,
    poster_path: "",
    requester_account_id: REQUESTER_BOB,
    requester_username: "bob",
    status: "failed",
    failure_reason: "radarr-main refused the request: root folder missing.",
    decided_by_account_id: mockAccount.id,
    decided_at: "2026-09-21T13:00:00Z",
    created_at: "2026-09-21T12:00:00Z",
    updated_at: "2026-09-21T13:30:00Z",
  }),
  mediaRequest({
    id: "5e4d3c2b-0000-4000-8000-000000000004",
    provider_id: "27205",
    title: "Inception",
    year: 2010,
    requester_account_id: mockAccount.id,
    requester_username: "admin",
    status: "available",
    decided_by_account_id: mockAccount.id,
    decided_at: "2026-09-19T12:00:00Z",
    created_at: "2026-09-18T09:00:00Z",
    updated_at: "2026-09-19T13:00:00Z",
  }),
];

let requestProfiles: RequestProfile[] = [...mockRequestProfiles];
let requests: MediaRequest[] = [...mockRequests];
let tmdbKeyConfigured = false;
let omdbKeyConfigured = false;
let createdProfiles = 0;

export function resetMockRequests(): void {
  resetMockDownloadManagers();
  requestProfiles = [...mockRequestProfiles];
  requests = [...mockRequests];
  tmdbKeyConfigured = false;
  omdbKeyConfigured = false;
  createdProfiles = 0;
  createdRequests = 0;
}

export function setMockTmdbKeyConfigured(configured: boolean): void {
  tmdbKeyConfigured = configured;
}

export function setMockOmdbKeyConfigured(configured: boolean): void {
  omdbKeyConfigured = configured;
}

// A key OMDb refuses, so the settings page can show the 502 answer.
export const REJECTED_OMDB_KEY = "rejected0";

const profilesQuerySchema = pageQuerySchema(MAX_PROFILE_CURSOR_LENGTH);
const requestsQuerySchema = pageQuerySchema(MAX_REQUEST_CURSOR_LENGTH);

function permissionDenial(permission: KnownPermission) {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes(permission)) {
    return envelope(403, "forbidden", `missing permission ${permission}`);
  }
  return undefined;
}

function anyPermissionDenial(needed: readonly KnownPermission[]) {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!needed.some((permission) => granted.includes(permission))) {
    return envelope(
      403,
      "forbidden",
      `missing permission ${needed.join(" or ")}`,
    );
  }
  return undefined;
}

function byName(a: RequestProfile, b: RequestProfile): number {
  return a.name.localeCompare(b.name, "en");
}

async function saveProfile(request: Request, id: string | undefined) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = requestProfileInputSchema.safeParse(await request.json());
  if (!input.success) {
    return envelope(422, "validation_failed", "invalid profile");
  }
  const existing = requestProfiles.find((profile) => profile.id === id);
  if (id !== undefined && existing === undefined) {
    return envelope(404, "not_found", "profile not found");
  }
  const name = input.data.name.toLowerCase();
  if (
    requestProfiles.some(
      (profile) => profile.id !== id && profile.name.toLowerCase() === name,
    )
  ) {
    return envelope(409, "already_exists", "a profile uses that name");
  }
  createdProfiles += existing === undefined ? 1 : 0;
  const ordinal = String(createdProfiles).padStart(2, "0");
  const profile: RequestProfile = {
    id: existing?.id ?? `9c1d2e3f-0000-4000-8000-0000000001${ordinal}`,
    ...input.data,
    created_at: existing?.created_at ?? "2026-09-23T12:00:00Z",
    updated_at: "2026-09-23T12:00:00Z",
  };
  requestProfiles = [
    ...requestProfiles.filter((candidate) => candidate.id !== profile.id),
    profile,
  ].sort(byName);
  return HttpResponse.json(profile, {
    status: existing === undefined ? 201 : 200,
  });
}

function removeProfile(id: string | readonly string[] | undefined) {
  if (typeof id !== "string" || !z.uuid().safeParse(id).success) {
    return envelope(422, "validation_failed", "invalid id");
  }
  if (!requestProfiles.some((profile) => profile.id === id)) {
    return envelope(404, "not_found", "profile not found");
  }
  if (requests.some((request) => request.profile_id === id)) {
    return envelope(409, "already_exists", "requests reference this profile");
  }
  requestProfiles = requestProfiles.filter((profile) => profile.id !== id);
  return new HttpResponse(null, { status: 204 });
}

function listRequests(url: URL) {
  if (!granted.includes("requests.approve")) {
    // A reader without requests.approve only ever sees their own.
    url.searchParams.set("requester_id", mockAccount.id);
  }
  const statuses = url.searchParams.getAll("status");
  const requesters = url.searchParams.getAll("requester_id");
  if (statuses.length > 1 || requesters.length > 1) {
    return envelope(422, "validation_failed", "repeated filter");
  }
  const status = requestStatusSchema.safeParse(statuses[0]);
  if (statuses[0] !== undefined && !status.success) {
    return envelope(422, "validation_failed", "invalid status");
  }
  if (
    requesters[0] !== undefined &&
    !z.uuid().safeParse(requesters[0]).success
  ) {
    return envelope(422, "validation_failed", "invalid requester_id");
  }
  const kind = mediaKindSchema.safeParse(url.searchParams.get("kind"));
  if (url.searchParams.has("kind") && !kind.success) {
    return envelope(422, "validation_failed", "invalid kind");
  }
  const sort = url.searchParams.get("sort") ?? "newest";
  if (sort !== "newest" && sort !== "oldest") {
    return envelope(422, "validation_failed", "invalid sort");
  }
  const items = requests.filter(
    (request) =>
      (!kind.success || request.kind === kind.data) &&
      (statuses[0] === undefined || request.status === statuses[0]) &&
      (requesters[0] === undefined ||
        request.requester_account_id === requesters[0]),
  );
  if (sort === "oldest") {
    items.reverse();
  }
  return pagedItems(url, requestsQuerySchema, items);
}

// What the mock library holds. Every other title is absent.
export const HELD_MOVIE_ID = "27205";
const MOCK_PUBLIC_LINK = {
  server_name: "Living room",
  url: "https://watch.example/web/#/details?id=11111111111141118111111111111111",
};
const mockHeldMovie: MetadataTitle = {
  kind: "movie",
  provider: "tmdb",
  provider_id: HELD_MOVIE_ID,
  title: "Inception",
  year: 2010,
  overview: "A thief who steals secrets through dreams is offered a way home.",
  poster_path: "/inception.jpg",
  backdrop_path: "/backdrop.jpg",
};

const OPEN_STATUSES = ["pending", "approved", "processing"];

// Profiles with an open request for the title, or for one of its seasons.
function claimedProfiles(
  kind: string,
  providerId: string,
  season?: number,
): string[] {
  const open = requests.filter(
    (request) =>
      request.kind === kind &&
      request.provider_id === providerId &&
      OPEN_STATUSES.includes(request.status) &&
      (season === undefined ||
        request.seasons.some((entry) => entry.number === season)),
  );
  return [...new Set(open.map((request) => request.profile_id))];
}

function openRequestState(
  kind: string,
  providerId: string,
  season?: number,
): "none" | "requested" | "processing" {
  const open = requests.filter(
    (request) =>
      request.kind === kind &&
      request.provider_id === providerId &&
      ["pending", "approved", "processing"].includes(request.status) &&
      (season === undefined ||
        request.seasons.some((entry) => entry.number === season)),
  );
  if (open.length === 0) {
    return "none";
  }
  return open.every((request) => request.status === "pending")
    ? "requested"
    : "processing";
}

// Browse pages number their titles; a few of them carry a mark.
const MOCK_BROWSE_MARKS: Readonly<Record<string, TitleAvailability>> = {
  "movie-7002": "available",
  "movie-7004": "processing",
  "movie-7009": "requested",
  "series-8002": "available",
  "series-8003": "partial",
};

function availabilityFor(kind: string, providerId: string): TitleAvailability {
  const marked = MOCK_BROWSE_MARKS[`${kind}-${providerId}`];
  if (marked !== undefined) {
    return marked;
  }
  if (kind === "movie" && providerId === HELD_MOVIE_ID) {
    return "available";
  }
  if (kind === "series" && providerId === "1396") {
    return "partial";
  }
  return openRequestState(kind, providerId);
}

function withStates(title: MetadataTitle): MetadataDiscoverTitle {
  return {
    ...title,
    ...mockTitleStates(title.kind, title.provider_id),
  };
}

// What every title answer adds: the account's own request and the library's.
function mockTitleStates(
  kind: string,
  providerId: string,
): Pick<MetadataDiscoverTitle, "request_state" | "availability"> {
  return {
    request_state: requestStateFor(kind, providerId),
    availability: availabilityFor(kind, providerId),
  };
}

// Takes back a pending request: the account's own, or any for an approver.
function cancelRequest(id: unknown) {
  const existing = requests.find((candidate) => candidate.id === id);
  if (
    existing === undefined ||
    (existing.requester_account_id !== mockAccount.id &&
      !granted.includes("requests.approve"))
  ) {
    return envelope(404, "not_found", "request not found");
  }
  if (existing.status !== "pending") {
    return envelope(409, "invalid_request_transition", "already decided");
  }
  const cancelled: MediaRequest = {
    ...existing,
    status: "cancelled",
    seasons: existing.seasons.map((season) => ({
      ...season,
      status: "cancelled",
    })),
  };
  requests = requests.map((candidate) =>
    candidate.id === id ? cancelled : candidate,
  );
  return HttpResponse.json(cancelled);
}

function deleteRequest(id: unknown) {
  const existing = requests.find((candidate) => candidate.id === id);
  if (existing === undefined) {
    return envelope(404, "not_found", "request not found");
  }
  if (["pending", "approved", "processing"].includes(existing.status)) {
    return envelope(409, "invalid_request_transition", "not finished");
  }
  requests = requests.filter((candidate) => candidate.id !== id);
  return new HttpResponse(null, { status: 204 });
}

function listRequesters() {
  const people = new Map(
    requests.map((request) => [
      request.requester_account_id,
      request.requester_username,
    ]),
  );
  return HttpResponse.json({
    items: [...people]
      .map(([account_id, username]) => ({ account_id, username }))
      .sort((a, b) => a.username.localeCompare(b.username, "en")),
  });
}

// An approver has no limit; anyone else has five movies a week and no limit
// on seasons.
function requestAllowance() {
  const used = requests.filter(
    (request) =>
      request.kind === "movie" &&
      request.requester_account_id === mockAccount.id &&
      request.status === "pending",
  ).length;
  return HttpResponse.json({
    movies: granted.includes("requests.approve")
      ? null
      : { limit: 5, used, remaining: Math.max(5 - used, 0), period_days: 7 },
    seasons: null,
  });
}

const requestClosingHandlers = [
  http.get(
    "*/api/v1/requests/requesters",
    jsonApi(() => permissionDenial("requests.approve") ?? listRequesters()),
  ),
  http.get(
    "*/api/v1/requests/quota",
    jsonApi(() => permissionDenial("requests.create") ?? requestAllowance()),
  ),
  http.post(
    "*/api/v1/requests/:id/cancel",
    jsonApi(
      ({ params }) =>
        anyPermissionDenial(["requests.read.own", "requests.approve"]) ??
        cancelRequest(params.id),
    ),
  ),
  http.delete(
    "*/api/v1/requests/:id",
    jsonApi(
      ({ params }) =>
        permissionDenial("requests.approve") ?? deleteRequest(params.id),
    ),
  ),
];

async function decideRequest(
  id: string | readonly string[] | undefined,
  verb: "approve" | "decline" | "close",
  request: Request,
) {
  if (typeof id !== "string" || !z.uuid().safeParse(id).success) {
    return envelope(422, "validation_failed", "invalid id");
  }
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = requestDecisionSchema.safeParse(await request.json());
  if (!input.success) {
    return envelope(422, "validation_failed", "invalid decision");
  }
  const existing = requests.find((candidate) => candidate.id === id);
  if (existing === undefined) {
    return envelope(404, "not_found", "request not found");
  }
  const reapproval = existing.status === "failed" && verb === "approve";
  const stuck =
    existing.status === "approved" || existing.status === "processing";
  if (
    verb === "close" ? !stuck : existing.status !== "pending" && !reapproval
  ) {
    return envelope(
      409,
      "invalid_request_transition",
      "request already decided",
    );
  }
  const status = verb === "approve" ? "approved" : "declined";
  const decided: MediaRequest = {
    ...existing,
    status,
    seasons: existing.seasons.map((season) => ({ ...season, status })),
    decision_reason:
      input.data.reason ?? (verb === "close" ? "Closed by an approver" : ""),
    failure_reason: "",
    download_manager_item_id: reapproval
      ? existing.download_manager_item_id
      : "",
    decided_by_account_id: mockAccount.id,
    decided_at: "2026-09-23T12:00:00Z",
    updated_at: "2026-09-23T12:00:00Z",
  };
  requests = requests.map((candidate) =>
    candidate.id === id ? decided : candidate,
  );
  return HttpResponse.json(decided);
}

async function storeTmdbKey(request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = metadataKeyRequestSchema.safeParse(await request.json());
  if (!input.success || input.data.api_key === INVALID_TMDB_KEY) {
    return envelope(422, "validation_failed", "invalid api key");
  }
  tmdbKeyConfigured = true;
  return HttpResponse.json({ configured: true });
}

async function storeOmdbKey(request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = metadataKeyRequestSchema.safeParse(await request.json());
  if (!input.success || !/^[A-Za-z0-9]{8,64}$/.test(input.data.api_key)) {
    return envelope(422, "validation_failed", "invalid api key");
  }
  if (input.data.api_key === REJECTED_OMDB_KEY) {
    return envelope(502, "metadata_provider_failure", "provider failure");
  }
  omdbKeyConfigured = true;
  return HttpResponse.json({ configured: true });
}

function removeOmdbKey() {
  if (!omdbKeyConfigured) {
    return envelope(404, "not_found", "no key stored");
  }
  omdbKeyConfigured = false;
  return new HttpResponse(null, { status: 204 });
}

// Scores answer only once a key is stored, as the server does. Every mock
// title shares one set of scores; the series has no Metacritic score.
function titleRatings(kind: "movie" | "series", id: unknown) {
  if (!/^[1-9][0-9]{0,19}$/.test(String(id))) {
    return envelope(422, "validation_failed", "invalid provider id");
  }
  if (!omdbKeyConfigured) {
    return HttpResponse.json({});
  }
  const shared = {
    imdb: { score: 8.0, votes: 912_345, source: "omdb" },
    rotten_tomatoes: { score: 83, votes: 0, source: "omdb" },
  };
  return HttpResponse.json(
    kind === "movie"
      ? { ...shared, metacritic: { score: 74, votes: 0, source: "omdb" } }
      : shared,
  );
}

function removeTmdbKey() {
  if (!tmdbKeyConfigured) {
    return envelope(404, "not_found", "no key stored");
  }
  tmdbKeyConfigured = false;
  return new HttpResponse(null, { status: 204 });
}

// The metadata provider's catalogue as the mock knows it. Searching matches
// on the title; "unconfigured" and "broken" exercise the two failure modes.
export const UNCONFIGURED_QUERY = "unconfigured";
export const BROKEN_QUERY = "broken";
export const QUOTA_MOVIE_ID = "550";
export const MISSING_TITLE_ID = "99999";
const MOCK_MOVIE_ID = "438631";

export const mockCatalogue: readonly MetadataTitle[] = [
  {
    kind: "movie",
    provider: "tmdb",
    provider_id: "949",
    title: "Heat",
    year: 1995,
    overview: "A group of professional bank robbers start to feel the heat.",
    poster_path: "/heat.jpg",
    backdrop_path: "/backdrop.jpg",
  },
  {
    kind: "movie",
    provider: "tmdb",
    provider_id: MOCK_MOVIE_ID,
    title: "Dune",
    year: 2021,
    overview:
      "Paul Atreides travels to the most dangerous planet in the universe.",
    poster_path: "",
    backdrop_path: "/backdrop.jpg",
  },
  {
    kind: "movie",
    provider: "tmdb",
    provider_id: QUOTA_MOVIE_ID,
    title: "Fight Club",
    year: 1999,
    overview: "An insomniac office worker forms an underground fight club.",
    poster_path: "/fight.jpg",
    backdrop_path: "/backdrop.jpg",
  },
  {
    kind: "series",
    provider: "tmdb",
    provider_id: "1396",
    title: "The Arrival",
    year: 2021,
    overview: "Strangers land in a small town and nothing is the same again.",
    poster_path: "/arrival.jpg",
    backdrop_path: "/backdrop.jpg",
  },
];

const mockSeasons: readonly MetadataSeries["seasons"][number][] = [
  {
    number: 0,
    name: "Specials",
    episode_count: 2,
    availability: "partial",
    requested: "none",
    episodes_available: 1,
    episodes_aired: 2,
    claimed_profile_ids: [],
  },
  {
    number: 1,
    name: "Season 1",
    episode_count: 8,
    air_date: "2021-03-01T00:00:00Z",
    availability: "available",
    requested: "none",
    episodes_available: 8,
    episodes_aired: 8,
    claimed_profile_ids: [],
  },
  {
    number: 2,
    name: "Season 2",
    episode_count: 8,
    air_date: "2022-03-01T00:00:00Z",
    availability: "partial",
    requested: "none",
    episodes_available: 3,
    episodes_aired: 8,
    claimed_profile_ids: [],
  },
  {
    number: 3,
    name: "Season 3",
    episode_count: 10,
    air_date: "2023-03-01T00:00:00Z",
    availability: "missing",
    requested: "none",
    episodes_available: 0,
    episodes_aired: 10,
    claimed_profile_ids: [],
  },
  {
    number: 4,
    name: "Season 4",
    episode_count: 6,
    air_date: "2027-01-02T00:00:00Z",
    availability: "missing",
    requested: "none",
    episodes_available: 0,
    episodes_aired: 0,
    claimed_profile_ids: [],
  },
];

function searchTitles(url: URL) {
  const q = url.searchParams.get("q") ?? "";
  const kind = url.searchParams.get("kind");
  if (
    q.trim() === "" ||
    q.length > 200 ||
    url.searchParams.getAll("q").length > 1
  ) {
    return envelope(422, "validation_failed", "invalid query");
  }
  if (kind !== null && !searchKindSchema.safeParse(kind).success) {
    return envelope(422, "validation_failed", "invalid kind");
  }
  if (q === UNCONFIGURED_QUERY) {
    return envelope(503, "metadata_not_configured", "no TMDB key");
  }
  if (q === BROKEN_QUERY) {
    return envelope(502, "metadata_provider_failure", "provider failed");
  }
  return HttpResponse.json(
    mockSearch(
      q.toLowerCase(),
      kind,
      url.searchParams.get("cursor"),
      [...mockCatalogue, mockHeldMovie],
      mockTitleStates,
    ),
  );
}

// A title page's rich detail: a cast member without a photo, related titles
// in both states, and the series facts only a series has.
function mockTitleDetails(
  kind: "movie" | "series",
  id: string,
): MetadataDetails {
  const related = (
    wanted: "movie" | "series",
    states: readonly TitleAvailability[],
  ) =>
    mockCatalogue
      .filter((title) => title.kind === wanted && title.provider_id !== id)
      .slice(0, states.length)
      .map((title, index) => ({
        ...title,
        request_state: "none" as const,
        availability: states[index] ?? "none",
      }));
  const movie = kind === "movie";
  return {
    tagline: movie ? "Beyond fear, destiny awaits." : "",
    status: movie ? "Released" : "Returning Series",
    certification: movie ? "PG-13" : "TV-MA",
    runtime_minutes: movie ? 155 : 52,
    vote_average: 7.8,
    vote_count: 12_000,
    original_language: "en",
    imdb_id: movie ? "tt1160419" : "",
    ...(movie ? {} : { tvdb_id: "81189" }),
    trailer_youtube_key: movie ? "n9xhJrPXop4" : "",
    budget: movie ? 165_000_000 : 0,
    revenue: movie ? 402_027_830 : 0,
    genres: ["Science Fiction", "Adventure"],
    keywords: ["desert", "based on novel or book"],
    genre_refs: [
      { id: 878, name: "Science Fiction" },
      { id: 12, name: "Adventure" },
    ],
    keyword_refs: [
      { id: 1826, name: "desert" },
      { id: 818, name: "based on novel or book" },
    ],
    watch_region: "US",
    production_countries: [{ code: "US", name: "United States of America" }],
    studios: [
      { id: 923, name: "Legendary Pictures", logo_path: "/legendary.png" },
    ],
    release_dates: movie
      ? [
          { type: "theatrical", date: "2021-10-22T00:00:00Z" },
          { type: "digital", date: "2021-12-03T00:00:00Z" },
        ]
      : [],
    watch_providers: [{ id: 1899, name: "Max", logo_path: "/max.jpg" }],
    cast: [
      {
        person_id: 1,
        name: "Timothée Chalamet",
        role: "Paul",
        profile_path: "/chalamet.jpg",
      },
      {
        person_id: 2,
        name: "Unpictured Actor",
        role: "Fremen",
        profile_path: "",
      },
    ],
    crew: [
      {
        person_id: 10,
        name: "Denis Villeneuve",
        role: "Director",
        profile_path: "",
      },
      {
        person_id: 11,
        name: "Jon Spaihts",
        role: "Screenplay",
        profile_path: "",
      },
    ],
    recommendations: related("movie", ["available", "none"]),
    similar: related("series", ["requested"]),
    collection: id === MOCK_MOVIE_ID ? mockCollectionRef : undefined,
    series: movie
      ? undefined
      : {
          creators: [
            {
              person_id: 20,
              name: "Ada Creator",
              role: "Creator",
              profile_path: "",
            },
          ],
          networks: [{ id: 49, name: "HBO", logo_path: "/hbo.png" }],
          first_air_date: "2021-03-01T00:00:00Z",
          last_air_date: "2023-03-01T00:00:00Z",
          next_episode: {
            season: 4,
            episode: 1,
            name: "Return",
            air_date: "2027-01-02T00:00:00Z",
          },
          season_count: 3,
          episode_count: 26,
          in_production: true,
        },
  };
}

function titleDetail(
  kind: "movie" | "series",
  id: string | readonly string[] | undefined,
  specials = false,
) {
  if (typeof id !== "string" || !/^[1-9][0-9]{0,19}$/.test(id)) {
    return envelope(422, "validation_failed", "invalid id");
  }
  const seasons = mockSeasons.filter((season) => specials || season.number > 0);
  const found = [...mockCatalogue, mockHeldMovie].find(
    (candidate) => candidate.kind === kind && candidate.provider_id === id,
  );
  if (found === undefined) {
    return envelope(404, "not_found", "title not found");
  }
  const title = withStates(found);
  const watch_links =
    title.availability === "available" || title.availability === "partial"
      ? [MOCK_PUBLIC_LINK]
      : [];
  const subscribed = followsTitle(kind, title.provider_id);
  return HttpResponse.json(
    kind === "series"
      ? {
          ...title,
          subscribed,
          watch_links,
          seasons: seasons.map((season) => ({
            ...season,
            requested: openRequestState(kind, id, season.number),
            claimed_profile_ids: claimedProfiles(kind, id, season.number),
          })),
          details: mockTitleDetails(kind, id),
        }
      : {
          ...title,
          subscribed,
          watch_links,
          claimed_profile_ids: claimedProfiles(kind, id),
          details: mockTitleDetails(kind, id),
        },
  );
}

// The account's title subscriptions and event preferences, reset with the
// session. Preferences default to everything on.
// A subscription is a number with the kinds that it means; no kind means that
// nobody said, and it counts for both.
let subscriptions = new Map<string, readonly string[]>();
let preferences: NotificationPreference[] | undefined;

export function resetMockNotificationPreferences(): void {
  subscriptions = new Map();
  preferences = undefined;
}

function followsTitle(kind: string, providerId: string): boolean {
  const kinds = subscriptions.get(providerId);
  return kinds !== undefined && (kinds.length === 0 || kinds.includes(kind));
}

// Without a kind, it follows as a version from before kinds did.
export function followTitle(providerId: string, kind: string | null): void {
  const kinds = subscriptions.get(providerId);
  if (kind === null || kinds?.length === 0) {
    subscriptions.set(providerId, kinds?.length ? ["movie", "series"] : []);
    return;
  }
  subscriptions.set(providerId, [...new Set([...(kinds ?? []), kind])].sort());
}

function unfollowTitle(providerId: string, kind: string | null): void {
  const kinds = subscriptions.get(providerId) ?? [];
  const known = kinds.length === 0 ? ["movie", "series"] : kinds;
  const left = known.filter((known) => kind !== null && known !== kind);
  if (left.length === 0 || !subscriptions.has(providerId)) {
    subscriptions.delete(providerId);
    return;
  }
  subscriptions.set(providerId, left);
}

// A calendar without dates that was read a minute ago. A test gives it more.
export function mockCalendar(): Calendar {
  return {
    items: [],
    truncated: false,
    read_at: new Date(Date.now() - 60_000).toISOString(),
    failure: null,
    left_out: 0,
    skipped: 0,
  };
}

// A series with the number of the movie Heat; only the followed list knows it.
const mockSameNumber: MetadataTitle = {
  kind: "series",
  provider: "tmdb",
  provider_id: "949",
  title: "Heatwave",
  year: 2004,
  overview: "",
  poster_path: "",
  backdrop_path: "",
};

// Every title that a number means, without a name when nobody knows it.
function followedMeaning(kind: string, id: string) {
  const title = [...mockCatalogue, mockHeldMovie, mockSameNumber].find(
    (candidate) => candidate.kind === kind && candidate.provider_id === id,
  );
  return {
    kind,
    provider: "tmdb",
    provider_id: id,
    title: title?.title ?? "",
    year: title?.year ?? 0,
    poster_path: title?.poster_path ?? "",
    request_state: "none",
    availability:
      id === HELD_MOVIE_ID && kind === "movie"
        ? "available"
        : openRequestState(kind, id),
  };
}

function followedTitles() {
  return [...subscriptions].flatMap(([provider_id, kinds]) =>
    (kinds.length === 0 ? [null] : kinds).map((kind) => ({
      provider: "tmdb",
      provider_id,
      kind,
      followed_at: "2026-12-31T12:00:00Z",
      titles: (kind === null ? ["movie", "series"] : [kind]).map((meaning) =>
        followedMeaning(meaning, provider_id),
      ),
    })),
  );
}

function currentPreferences(): NotificationPreference[] {
  return (
    preferences ??
    notificationEventTypeSchema.options.map((event_type) => ({
      event_type,
      enabled: true,
    }))
  );
}

let createdRequests = 0;

async function createRequest(request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = createMediaRequestSchema.safeParse(await request.json());
  if (!input.success) {
    return envelope(422, "validation_failed", "invalid request");
  }
  const title = [...mockCatalogue, mockHeldMovie].find(
    (candidate) =>
      candidate.kind === input.data.kind &&
      candidate.provider_id === input.data.provider_id,
  );
  const profile = requestProfiles.find((p) => p.id === input.data.profile_id);
  if (title === undefined || profile === undefined) {
    return envelope(404, "not_found", "title or profile not found");
  }
  if (!profile.kinds.includes(input.data.kind)) {
    return envelope(422, "validation_failed", "profile does not accept kind");
  }
  if (input.data.provider_id === QUOTA_MOVIE_ID) {
    return envelope(422, "request_quota_exceeded", "quota exceeded");
  }
  if (title.provider_id === HELD_MOVIE_ID && !profile.separate_copy) {
    return envelope(409, "title_already_available", "already available");
  }
  const active = requests.filter(
    (existing) =>
      existing.provider_id === input.data.provider_id &&
      existing.kind === input.data.kind &&
      existing.profile_id === profile.id &&
      existing.status !== "declined" &&
      existing.status !== "cancelled" &&
      existing.status !== "available" &&
      existing.status !== "failed",
  );
  const overlap = active.some(
    (existing) =>
      existing.kind === "movie" ||
      existing.seasons.some((season) =>
        input.data.seasons.includes(season.number),
      ),
  );
  if (overlap) {
    return envelope(409, "already_exists", "already requested");
  }
  createdRequests += 1;
  const status =
    granted.includes("requests.approve") ||
    granted.includes("requests.auto_approve")
      ? "approved"
      : "pending";
  const created: MediaRequest = {
    id: `5e4d3c2b-0000-4000-8000-0000000002${String(createdRequests).padStart(2, "0")}`,
    kind: title.kind,
    provider: "tmdb",
    provider_id: title.provider_id,
    title: title.title,
    year: title.year,
    poster_path: title.poster_path,
    requester_account_id: mockAccount.id,
    requester_username: "admin",
    profile_id: profile.id,
    status,
    seasons: input.data.seasons.map((number) => ({ number, status })),
    decision_reason: "",
    failure_reason: "",
    download_manager_id: "",
    download_manager_item_id: "",
    dispatch_quality_profile: "",
    dispatch_root_folder: "",
    dispatch_tags: [],
    decided_by_account_id: status === "approved" ? mockAccount.id : "",
    ...(status === "approved" ? { decided_at: "2026-09-23T12:00:00Z" } : {}),
    created_at: "2026-09-23T12:00:00Z",
    updated_at: "2026-09-23T12:00:00Z",
  };
  requests = [created, ...requests];
  return HttpResponse.json(created, { status: 201 });
}

// Download managers the mock server starts with, ordered by name. The
// hostname below exercises a failed probe.
export const UNREACHABLE_MANAGER_HOST = "unreachable.example";
export const MANAGER_RADARR_ID = "7d8e9f0a-0000-4000-8000-000000000001";
export const MANAGER_SONARR_ID = "7d8e9f0a-0000-4000-8000-000000000002";
const MAX_MANAGER_CURSOR_LENGTH = 400;

export const mockDownloadManagers: readonly DownloadManager[] = [
  {
    id: MANAGER_RADARR_ID,
    kind: "radarr",
    name: "radarr-main",
    base_url: "https://radarr.example",
    allow_insecure: false,
    created_at: "2026-09-14T10:00:00Z",
    updated_at: "2026-09-14T10:00:00Z",
  },
  {
    id: MANAGER_SONARR_ID,
    kind: "sonarr",
    name: "sonarr-main",
    base_url: "http://10.0.0.7:8989",
    allow_insecure: true,
    created_at: "2026-09-14T10:00:00Z",
    updated_at: "2026-09-14T10:00:00Z",
  },
];

const mockManagerOptions: Readonly<Record<string, DownloadManagerOptions>> = {
  [MANAGER_RADARR_ID]: {
    quality_profiles: [
      { id: "1", name: "HD-1080p" },
      { id: "2", name: "Ultra-HD" },
    ],
    root_folders: [
      { id: "/data/movies", name: "/data/movies" },
      { id: "/data/movies4k", name: "/data/movies4k" },
    ],
    tags: [
      { id: "1", name: "bloom" },
      { id: "2", name: "4k" },
    ],
  },
  [MANAGER_SONARR_ID]: {
    quality_profiles: [{ id: "1", name: "Any" }],
    root_folders: [{ id: "/data/tv", name: "/data/tv" }],
    tags: [],
  },
};

let downloadManagers: DownloadManager[] = [...mockDownloadManagers];
let registeredManagers = 0;

export function resetMockDownloadManagers(): void {
  downloadManagers = [...mockDownloadManagers];
  registeredManagers = 0;
}

const managersQuerySchema = pageQuerySchema(MAX_MANAGER_CURSOR_LENGTH);

async function registerManager(request: Request) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = registerDownloadManagerRequestSchema.safeParse(
    await request.json(),
  );
  if (
    !input.success ||
    input.data.base_url.startsWith("http://") !== input.data.allow_insecure
  ) {
    return envelope(422, "validation_failed", "invalid download manager");
  }
  const name = input.data.name.toLowerCase();
  if (downloadManagers.some((m) => m.name.toLowerCase() === name)) {
    return envelope(409, "already_exists", "a download manager uses that name");
  }
  if (new URL(input.data.base_url).hostname === UNREACHABLE_MANAGER_HOST) {
    return envelope(
      502,
      "download_manager_failure",
      "probe failed",
      {},
      "unreachable",
    );
  }
  registeredManagers += 1;
  const ordinal = String(registeredManagers).padStart(2, "0");
  const manager: DownloadManager = {
    id: `7d8e9f0a-0000-4000-8000-0000000001${ordinal}`,
    kind: input.data.kind,
    name: input.data.name,
    base_url: input.data.base_url.replace(/\/+$/u, ""),
    allow_insecure: input.data.allow_insecure,
    created_at: "2026-09-23T12:00:00Z",
    updated_at: "2026-09-23T12:00:00Z",
  };
  downloadManagers = [...downloadManagers, manager].sort((a, b) =>
    a.name.localeCompare(b.name, "en"),
  );
  const kind = input.data.kind === "radarr" ? "movie" : "series";
  return HttpResponse.json(
    {
      manager,
      info: {
        name: input.data.kind === "radarr" ? "Radarr" : "Sonarr",
        version: "5.0.0",
        capabilities: { kinds: [kind] },
      },
    },
    { status: 201 },
  );
}

function removeManager(id: string | readonly string[] | undefined) {
  if (typeof id !== "string" || !z.uuid().safeParse(id).success) {
    return envelope(422, "validation_failed", "invalid id");
  }
  const manager = downloadManagers.find((m) => m.id === id);
  if (manager === undefined) {
    return envelope(404, "not_found", "download manager not found");
  }
  if (
    requestProfiles.some(
      (profile) => profile.download_manager_instance === manager.name,
    )
  ) {
    return envelope(409, "download_manager_in_use", "profiles reference it");
  }
  downloadManagers = downloadManagers.filter((m) => m.id !== id);
  return new HttpResponse(null, { status: 204 });
}

function managerOptions(id: string | readonly string[] | undefined) {
  if (typeof id !== "string" || !downloadManagers.some((m) => m.id === id)) {
    return envelope(404, "not_found", "download manager not found");
  }
  const options = mockManagerOptions[id];
  return HttpResponse.json(
    options ?? { quality_profiles: [], root_folders: [], tags: [] },
  );
}

function requestProgress(id: string | readonly string[] | undefined) {
  const request = requests.find((candidate) => candidate.id === id);
  if (request === undefined) {
    return envelope(404, "not_found", "request not found");
  }
  if (request.download_manager_item_id === "") {
    return envelope(404, "download_manager_not_found", "not dispatched");
  }
  return HttpResponse.json({
    status: "downloading",
    size: 4_000_000_000,
    size_left: 1_000_000_000,
    estimated_completion: "2026-09-23T13:30:00Z",
  });
}

const downloadManagerHandlers = [
  http.get(
    "*/api/v1/download-managers",
    jsonApi(
      ({ request }) =>
        permissionDenial("admin.settings") ??
        pagedItems(new URL(request.url), managersQuerySchema, downloadManagers),
    ),
  ),
  http.post(
    "*/api/v1/download-managers",
    jsonApi(
      async ({ request }) =>
        permissionDenial("admin.settings") ?? (await registerManager(request)),
    ),
  ),
  http.delete(
    "*/api/v1/download-managers/:id",
    jsonApi(
      ({ params }) =>
        permissionDenial("admin.settings") ?? removeManager(params.id),
    ),
  ),
  http.get(
    "*/api/v1/download-managers/:id/options",
    jsonApi(
      ({ params }) =>
        permissionDenial("admin.settings") ?? managerOptions(params.id),
    ),
  ),
  http.get(
    "*/api/v1/requests/:id/progress",
    jsonApi(
      ({ params }) =>
        anyPermissionDenial(["requests.read.own", "requests.approve"]) ??
        requestProgress(params.id),
    ),
  ),
];

const requestHandlers = [
  ...requestClosingHandlers,
  ...downloadManagerHandlers,
  http.get(
    "*/api/v1/request-profiles",
    jsonApi(
      ({ request }) =>
        anyPermissionDenial(["requests.create", "admin.settings"]) ??
        pagedItems(new URL(request.url), profilesQuerySchema, requestProfiles),
    ),
  ),
  http.post(
    "*/api/v1/request-profiles",
    jsonApi(
      async ({ request }) =>
        permissionDenial("admin.settings") ??
        (await saveProfile(request, undefined)),
    ),
  ),
  http.put(
    "*/api/v1/request-profiles/:id",
    jsonApi(async ({ params, request }) => {
      const denied = permissionDenial("admin.settings");
      if (denied !== undefined) {
        return denied;
      }
      if (
        typeof params.id !== "string" ||
        !z.uuid().safeParse(params.id).success
      ) {
        return envelope(422, "validation_failed", "invalid id");
      }
      return saveProfile(request, params.id);
    }),
  ),
  http.delete(
    "*/api/v1/request-profiles/:id",
    jsonApi(
      ({ params }) =>
        permissionDenial("admin.settings") ?? removeProfile(params.id),
    ),
  ),
  http.get(
    "*/api/v1/requests",
    jsonApi(
      ({ request }) =>
        anyPermissionDenial(["requests.read.own", "requests.approve"]) ??
        listRequests(new URL(request.url)),
    ),
  ),
  http.post(
    "*/api/v1/requests",
    jsonApi(
      async ({ request }) =>
        permissionDenial("requests.create") ?? (await createRequest(request)),
    ),
  ),
  http.get(
    "*/api/v1/metadata/search",
    jsonApi(
      ({ request }) =>
        permissionDenial("requests.create") ??
        searchTitles(new URL(request.url)),
    ),
  ),
  http.get(
    "*/api/v1/me/notification-preferences",
    jsonApi(
      () =>
        permissionDenial("notifications.manage.own") ??
        HttpResponse.json(currentPreferences()),
    ),
  ),
  http.put(
    "*/api/v1/me/notification-preferences",
    jsonApi(async ({ request }) => {
      const denied = permissionDenial("notifications.manage.own");
      if (denied !== undefined) {
        return denied;
      }
      if (!sendsJson(request)) {
        return envelope(415, "unsupported_media_type", "expected JSON");
      }
      const body = notificationPreferencesSchema.safeParse(
        await request.json(),
      );
      if (!body.success) {
        return envelope(422, "validation_failed", "incomplete matrix");
      }
      preferences = body.data;
      return HttpResponse.json(preferences);
    }),
  ),
  http.post(
    "*/api/v1/titles/tmdb/:id/subscription",
    jsonApi(({ params, request }) => {
      const denied = permissionDenial("notifications.manage.own");
      if (denied !== undefined) {
        return denied;
      }
      if (!/^[1-9][0-9]{0,19}$/.test(String(params.id))) {
        return envelope(422, "validation_failed", "invalid provider id");
      }
      if (subscriptions.size >= 500 && !subscriptions.has(String(params.id))) {
        return envelope(
          422,
          "title_subscription_limit_exceeded",
          "at most 500 titles",
        );
      }
      followTitle(
        String(params.id),
        new URL(request.url).searchParams.get("kind"),
      );
      return new HttpResponse(null, { status: 204 });
    }),
  ),
  http.delete(
    "*/api/v1/titles/tmdb/:id/subscription",
    jsonApi(({ params, request }) => {
      const denied = permissionDenial("notifications.manage.own");
      if (denied !== undefined) {
        return denied;
      }
      if (!/^[1-9][0-9]{0,19}$/.test(String(params.id))) {
        return envelope(422, "validation_failed", "invalid provider id");
      }
      unfollowTitle(
        String(params.id),
        new URL(request.url).searchParams.get("kind"),
      );
      return new HttpResponse(null, { status: 204 });
    }),
  ),
  http.get(
    "*/api/v1/calendar",
    jsonApi(
      () =>
        anyPermissionDenial(["requests.create", "requests.read.own"]) ??
        HttpResponse.json(mockCalendar()),
    ),
  ),
  http.get(
    "*/api/v1/me/followed-titles",
    jsonApi(
      () =>
        permissionDenial("notifications.manage.own") ??
        HttpResponse.json({ items: followedTitles(), next_cursor: "" }),
    ),
  ),
  http.put(
    "*/api/v1/me/followed-titles/tmdb/:id",
    jsonApi(async ({ params, request }) => {
      const denied = permissionDenial("notifications.manage.own");
      if (denied !== undefined) {
        return denied;
      }
      const id = String(params.id);
      if (!subscriptions.has(id)) {
        return envelope(404, "not_found", "resource not found");
      }
      const body = z
        .object({ kinds: z.array(z.enum(["movie", "series"])).min(1) })
        .parse(await request.json());
      subscriptions.set(id, [...body.kinds].sort());
      return new HttpResponse(null, { status: 204 });
    }),
  ),
  http.get(
    "*/api/v1/metadata/movies/:id",
    jsonApi(
      ({ params }) =>
        permissionDenial("requests.create") ?? titleDetail("movie", params.id),
    ),
  ),
  http.get(
    "*/api/v1/metadata/series/:id",
    jsonApi(
      ({ params, request }) =>
        permissionDenial("requests.create") ??
        titleDetail(
          "series",
          params.id,
          new URL(request.url).searchParams.get("include_specials") === "true",
        ),
    ),
  ),
  http.get(
    "*/api/v1/metadata/movies/:id/ratings",
    jsonApi(
      ({ params }) =>
        permissionDenial("requests.create") ?? titleRatings("movie", params.id),
    ),
  ),
  http.get(
    "*/api/v1/metadata/series/:id/ratings",
    jsonApi(
      ({ params }) =>
        permissionDenial("requests.create") ??
        titleRatings("series", params.id),
    ),
  ),
  http.post(
    "*/api/v1/requests/:id/approve",
    jsonApi(
      async ({ params, request }) =>
        permissionDenial("requests.approve") ??
        (await decideRequest(params.id, "approve", request)),
    ),
  ),
  http.post(
    "*/api/v1/requests/:id/close",
    jsonApi(
      async ({ params, request }) =>
        permissionDenial("requests.approve") ??
        (await decideRequest(params.id, "close", request)),
    ),
  ),
  http.post(
    "*/api/v1/requests/:id/decline",
    jsonApi(
      async ({ params, request }) =>
        permissionDenial("requests.approve") ??
        (await decideRequest(params.id, "decline", request)),
    ),
  ),
  http.get(
    "*/api/v1/metadata/providers/tmdb/key",
    jsonApi(
      () =>
        permissionDenial("admin.settings") ??
        HttpResponse.json({ configured: tmdbKeyConfigured }),
    ),
  ),
  http.put(
    "*/api/v1/metadata/providers/tmdb/key",
    jsonApi(
      async ({ request }) =>
        permissionDenial("admin.settings") ?? (await storeTmdbKey(request)),
    ),
  ),
  http.delete(
    "*/api/v1/metadata/providers/tmdb/key",
    jsonApi(() => permissionDenial("admin.settings") ?? removeTmdbKey()),
  ),
  http.get(
    "*/api/v1/metadata/providers/omdb/key",
    jsonApi(
      () =>
        permissionDenial("admin.settings") ??
        HttpResponse.json({ configured: omdbKeyConfigured }),
    ),
  ),
  http.put(
    "*/api/v1/metadata/providers/omdb/key",
    jsonApi(
      async ({ request }) =>
        permissionDenial("admin.settings") ?? (await storeOmdbKey(request)),
    ),
  ),
  http.delete(
    "*/api/v1/metadata/providers/omdb/key",
    jsonApi(() => permissionDenial("admin.settings") ?? removeOmdbKey()),
  ),
];

// Statistics the mock server answers for any window: fixed rankings and
// breakdowns, a daily series as long as the window, and flat patterns. The
// window in the answer echoes the request so the UI can show it.
const STATS_ZONE_MAX_BYTES = 64;

function statsWindow(url: URL) {
  const from = url.searchParams.get("from");
  const to = url.searchParams.get("to");
  const allTime = url.searchParams.get("range") === "all";
  const daysRaw = url.searchParams.get("days") ?? "30";
  const tz = url.searchParams.get("tz") ?? "UTC";
  const serverId = url.searchParams.get("media_server_id") ?? "";
  const libraryId = url.searchParams.get("library_id") ?? "";
  if (
    !/^[0-9]{1,3}$/.test(daysRaw) ||
    Number(daysRaw) < 1 ||
    Number(daysRaw) > 365 ||
    tz === "" ||
    new TextEncoder().encode(tz).length > STATS_ZONE_MAX_BYTES ||
    (serverId !== "" && !z.uuid().safeParse(serverId).success) ||
    (libraryId !== "" && (serverId === "" || libraryId.length > 128))
  ) {
    return undefined;
  }
  if ((from === null) !== (to === null)) {
    return undefined;
  }
  // The mock's history began two years before its last day.
  const days = allTime
    ? 730
    : from !== null && to !== null
      ? Math.round((Date.parse(to) - Date.parse(from)) / 86_400_000) + 1
      : Number(daysRaw);
  if (!Number.isInteger(days) || days < 1) {
    return undefined;
  }
  const end = new Date(
    to === null
      ? "2026-09-24T00:00:00Z"
      : Date.parse(`${to}T00:00:00Z`) + 86_400_000,
  );
  const start = new Date(end.getTime() - days * 86_400_000);
  return {
    days,
    start: start.toISOString(),
    end: end.toISOString(),
    media_server_id: serverId,
    time_zone: tz,
    bucket: days <= 366 ? "day" : days <= 1827 ? "week" : "month",
  };
}

const statsTitles = [
  {
    kind: "music",
    media_server_id: CABIN,
    key: "i-20",
    item_id: "i-20",
    name: "So What",
    plays: 5,
    watch_seconds: 2_700,
    unique_users: 1,
    last_watched_at: "2026-09-19T08:00:00Z",
  },
  {
    kind: "movie",
    media_server_id: LIVING_ROOM,
    key: "i-4",
    item_id: "i-4",
    name: "Ronin",
    plays: 6,
    watch_seconds: 39_600,
    unique_users: 1,
    last_watched_at: "2026-09-22T22:02:00Z",
  },
  {
    kind: "movie",
    media_server_id: CABIN,
    key: "i-9",
    item_id: "i-9",
    name: "Heat",
    plays: 3,
    watch_seconds: 28_800,
    unique_users: 2,
    last_watched_at: "2026-09-20T21:00:00Z",
  },
  {
    kind: "series",
    media_server_id: CABIN,
    key: "The Arrival",
    item_id: "s-1",
    name: "The Arrival",
    plays: 14,
    watch_seconds: 36_120,
    unique_users: 2,
    last_watched_at: "2026-09-23T21:44:00Z",
  },
] as const;

const statsUsers = [
  {
    media_server_id: CABIN,
    media_user_id: "u-alice",
    username: "alice",
    plays: 17,
    watch_seconds: 64_920,
    last_watched_at: "2026-09-23T21:44:00Z",
    media_server_name: "Cabin",
    last_client: "Jellyfin Web",
    last_item_id: "i-3",
    last_item_name: "The Arrival",
    last_series_name: "Fringe",
  },
  {
    media_server_id: LIVING_ROOM,
    media_user_id: "u-bob",
    username: "bob",
    plays: 6,
    watch_seconds: 39_600,
    last_watched_at: "2026-09-22T22:02:00Z",
    media_server_name: "Living room",
    last_client: "Findroid",
    last_item_id: "i-4",
    last_item_name: "Ronin",
    last_series_name: "",
  },
] as const;

const statsBreakdowns = {
  clients: [
    { name: "Jellyfin Web", plays: 15, watch_seconds: 60_000 },
    { name: "Findroid", plays: 8, watch_seconds: 44_520 },
  ],
  devices: [
    { name: "Living room TV", plays: 15, watch_seconds: 60_000 },
    { name: "Pixel", plays: 8, watch_seconds: 44_520 },
  ],
  play_methods: [
    { name: "direct_play", plays: 20, watch_seconds: 90_000 },
    { name: "transcode", plays: 3, watch_seconds: 14_520 },
  ],
  transcode_reasons: [
    { name: "AudioCodecNotSupported", plays: 3, watch_seconds: 14_520 },
    { name: "ContainerNotSupported", plays: 1, watch_seconds: 3_600 },
  ],
};

// One point per day, or per seven days in a long window.
function statsDailyItems(window: Readonly<{ days: number; end: string }>) {
  const step = window.days <= 366 ? 1 : 7;
  const count = Math.ceil(window.days / step);
  return Array.from({ length: count }, (_, index) => {
    const day = new Date(
      Date.parse(window.end) - (count - index) * step * 86_400_000,
    );
    const plays = index % 3 === 0 ? 0 : (index % 5) + 1;
    return {
      date: day.toISOString().slice(0, 10),
      plays,
      watch_seconds: plays * 3600,
    };
  });
}

// The signed-in account's media-user links. Alice on Cabin by default;
// tests clear or extend the list.
export const mockOwnLinks: readonly AccountMediaUser[] = [
  {
    account_id: "2f5b8c1d-0000-4000-8000-000000000001",
    media_server_id: CABIN,
    media_server_name: "Cabin",
    media_user_id: "u-alice",
    username: "alice",
    source: "match",
    created_at: "2026-09-20T10:00:00Z",
    updated_at: "2026-09-20T10:00:00Z",
  },
];

let ownLinks: readonly AccountMediaUser[] = mockOwnLinks;

export function setMockOwnLinks(next: readonly AccountMediaUser[]): void {
  ownLinks = next;
}

export function resetMockOwnLinks(): void {
  ownLinks = mockOwnLinks;
}

const mockMediaServerUsers: Readonly<
  Record<string, readonly MediaServerUser[]>
> = {
  [CABIN]: [
    { id: "u-alice", name: "alice" },
    { id: "u-carol", name: "carol" },
  ],
  [LIVING_ROOM]: [{ id: "u-bob", name: "bob" }],
};

function linkAccountMediaUser(
  accountId: string | readonly string[] | undefined,
  serverId: string | readonly string[] | undefined,
  mediaUserId: unknown,
) {
  if (
    typeof accountId !== "string" ||
    typeof serverId !== "string" ||
    !z.uuid().safeParse(accountId).success ||
    !z.uuid().safeParse(serverId).success ||
    typeof mediaUserId !== "string" ||
    mediaUserId === ""
  ) {
    return envelope(422, "validation_failed", "invalid link");
  }
  const server = mediaServers.find((candidate) => candidate.id === serverId);
  const user = (mockMediaServerUsers[serverId] ?? []).find(
    (candidate) => candidate.id === mediaUserId,
  );
  if (
    server === undefined ||
    user === undefined ||
    !authority.accounts().some((account) => account.id === accountId)
  ) {
    return envelope(404, "not_found", "server, user, or account not found");
  }
  const link: AccountMediaUser = {
    account_id: accountId,
    media_server_id: serverId,
    media_server_name: server.name,
    media_user_id: user.id,
    username: user.name,
    source: "admin",
    created_at: "2026-09-27T12:00:00Z",
    updated_at: "2026-09-27T12:00:00Z",
  };
  authority.link(accountId, serverId, user.id, user.name);
  if (accountId !== mockAccount.id) {
    return HttpResponse.json(link);
  }
  ownLinks = [
    ...ownLinks.filter((candidate) => candidate.media_server_id !== serverId),
    link,
  ];
  return HttpResponse.json(link);
}

function ownStatsDenial() {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("stats.read.own")) {
    return envelope(403, "forbidden", "missing permission stats.read.own");
  }
  return undefined;
}

function statsDenial() {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("stats.read.all")) {
    return envelope(403, "forbidden", "missing permission stats.read.all");
  }
  return undefined;
}

function statsReport(
  url: URL,
  build: (
    window: NonNullable<ReturnType<typeof statsWindow>>,
  ) => Record<string, unknown>,
) {
  const window = statsWindow(url);
  if (window === undefined) {
    return envelope(422, "validation_failed", "invalid statistics parameters");
  }
  return HttpResponse.json(build(window));
}

export const statsLibraries = [
  {
    media_server_id: CABIN,
    library_id: "lib-movies",
    library_name: "Movies",
    plays: 12,
    watch_seconds: 61_200,
    unique_users: 2,
    unique_titles: 2,
    last_watched_at: "2026-09-23T21:44:00Z",
  },
  {
    media_server_id: LIVING_ROOM,
    library_id: "lib-shows",
    library_name: "Shows",
    plays: 8,
    watch_seconds: 39_600,
    unique_users: 1,
    unique_titles: 1,
    last_watched_at: "2026-09-22T20:10:00Z",
  },
  {
    media_server_id: CABIN,
    library_id: "",
    library_name: "",
    plays: 3,
    watch_seconds: 3_720,
    unique_users: 1,
    unique_titles: 1,
    last_watched_at: "2026-09-01T09:00:00Z",
  },
] as const;

const statsHandlers = [
  http.get(
    "*/api/v1/stats/libraries",
    jsonApi(
      ({ request }) =>
        statsDenial() ??
        statsReport(new URL(request.url), (window) => ({
          window,
          items: statsLibraries.filter(
            (library) =>
              window.media_server_id === "" ||
              library.media_server_id === window.media_server_id,
          ),
        })),
    ),
  ),
  http.get(
    "*/api/v1/stats/overview",
    jsonApi(
      ({ request }) =>
        statsDenial() ??
        statsReport(new URL(request.url), (window) => ({
          window,
          totals: {
            plays: 23,
            watch_seconds: 104_520,
            unique_users: 2,
            unique_titles: 3,
          },
          titles: statsTitles,
          users: statsUsers,
          ...statsBreakdowns,
        })),
    ),
  ),
  http.get(
    "*/api/v1/stats/daily",
    jsonApi(
      ({ request }) =>
        statsDenial() ??
        statsReport(new URL(request.url), (window) => ({
          window,
          items: statsDailyItems(window),
        })),
    ),
  ),
  http.get(
    "*/api/v1/stats/concurrency",
    jsonApi(
      ({ request }) =>
        statsDenial() ??
        statsReport(new URL(request.url), (window) => ({
          window,
          items: statsDailyItems(window).map((item) => ({
            date: item.date,
            peak: Math.min(item.plays, 3),
          })),
          unmeasured_plays: window.days > 366 ? 1_240 : 0,
        })),
    ),
  ),
  http.get(
    "*/api/v1/stats/patterns",
    jsonApi(
      ({ request }) =>
        statsDenial() ??
        statsReport(new URL(request.url), (window) => ({
          window,
          weekdays: Array.from({ length: 7 }, (_, weekday) => ({
            weekday,
            plays: weekday === 6 ? 9 : weekday === 0 ? 7 : 1,
            watch_seconds: weekday === 6 ? 32_400 : 3_600,
          })),
          hours: Array.from({ length: 24 }, (_, hour) => ({
            hour,
            plays: hour === 21 ? 12 : hour >= 18 && hour <= 23 ? 3 : 0,
            watch_seconds: hour >= 18 && hour <= 23 ? 7_200 : 0,
          })),
        })),
    ),
  ),
  http.get(
    "*/api/v1/stats/titles",
    jsonApi(({ request }) => {
      const denied = statsDenial();
      if (denied !== undefined) {
        return denied;
      }
      const url = new URL(request.url);
      const kind = url.searchParams.get("kind");
      if (
        kind !== "movie" &&
        kind !== "series" &&
        kind !== "music" &&
        kind !== "other"
      ) {
        return envelope(422, "validation_failed", "invalid kind");
      }
      const order = url.searchParams.get("order") ?? "plays";
      if (order !== "plays" && order !== "unique_users") {
        return envelope(422, "validation_failed", "invalid order");
      }
      return statsReport(url, (window) => ({
        window,
        kind,
        items: [...statsTitles]
          .filter((title) => title.kind === kind)
          .sort((a, b) => b[order] - a[order] || b.plays - a.plays),
      }));
    }),
  ),
  http.get(
    "*/api/v1/stats/users",
    jsonApi(
      ({ request }) =>
        statsDenial() ??
        statsReport(new URL(request.url), (window) => ({
          window,
          items: statsUsers,
        })),
    ),
  ),
  http.get(
    "*/api/v1/media-servers/:id/users",
    jsonApi(({ params }) => {
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      const server = mediaServers.find(
        (candidate) => candidate.id === params.id,
      );
      if (server === undefined) {
        return envelope(404, "not_found", "media server not found");
      }
      return HttpResponse.json({
        items: mockMediaServerUsers[server.id] ?? [],
      });
    }),
  ),
  http.put(
    "*/api/v1/accounts/:id/media-users/:serverId",
    jsonApi(async ({ request, params }) => {
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      if (!sendsJson(request)) {
        return envelope(415, "unsupported_media_type", "expected JSON");
      }
      const body: unknown = await request.json();
      const mediaUserId =
        typeof body === "object" && body !== null && "media_user_id" in body
          ? body.media_user_id
          : undefined;
      return linkAccountMediaUser(params.id, params.serverId, mediaUserId);
    }),
  ),
  http.get(
    "*/api/v1/me/media-users",
    jsonApi(() => ownStatsDenial() ?? HttpResponse.json({ items: ownLinks })),
  ),
  http.get(
    "*/api/v1/stats/me",
    jsonApi(({ request }) => {
      const denied = ownStatsDenial();
      if (denied !== undefined) {
        return denied;
      }
      const url = new URL(request.url);
      const wanted = url.searchParams.get("media_server_id") ?? "";
      const link = ownLinks.find(
        (candidate) => wanted === "" || candidate.media_server_id === wanted,
      );
      if (link === undefined) {
        return envelope(404, "media_user_not_linked", "no linked media user");
      }
      const user = statsUsers.find(
        (candidate) =>
          candidate.media_server_id === link.media_server_id &&
          candidate.media_user_id === link.media_user_id,
      );
      if (user === undefined) {
        return envelope(404, "not_found", "user not found");
      }
      return statsReport(url, (window) => ({
        window: {
          ...window,
          media_server_id: link.media_server_id,
          media_user_id: link.media_user_id,
        },
        ...userReport(user, window),
      }));
    }),
  ),
  http.get(
    "*/api/v1/stats/users/:serverId/:userId",
    jsonApi(({ request, params }) => {
      const denied = statsDenial();
      if (denied !== undefined) {
        return denied;
      }
      const user = statsUsers.find(
        (candidate) =>
          candidate.media_server_id === params.serverId &&
          candidate.media_user_id === params.userId,
      );
      if (user === undefined) {
        return envelope(404, "not_found", "user not found");
      }
      return statsReport(new URL(request.url), (window) => ({
        window,
        ...userReport(user, window),
      }));
    }),
  ),
];

function userReport(
  user: (typeof statsUsers)[number],
  window: Readonly<{ days: number; end: string }>,
) {
  return {
    totals: {
      plays: user.plays,
      watch_seconds: user.watch_seconds,
      unique_users: 1,
      unique_titles: 2,
    },
    titles: statsTitles.filter(
      (t) => t.media_server_id === user.media_server_id,
    ),
    ...statsBreakdowns,
    daily: statsDailyItems(window),
    watches: mockPlaybackHistory.filter(
      (watch) => watch.media_user_id === user.media_user_id,
    ),
  };
}

// ---- notification channels. The hostname below exercises a failed probe
// or test send; deliveries belong to a channel and are newest first.
export const UNREACHABLE_CHANNEL_HOST = "unreachable.example";
export const CHANNEL_WEBHOOK_ID = "9a1b2c3d-0000-4000-8000-000000000001";
export const CHANNEL_DISCORD_ID = "9a1b2c3d-0000-4000-8000-000000000002";
const MAX_CHANNEL_CURSOR_LENGTH = 256;

const blankCredentials = {
  url_set: false,
  shared_secret_set: false,
  password_set: false,
} as const;

export const mockNotificationChannels: readonly NotificationChannel[] = [
  {
    id: CHANNEL_DISCORD_ID,
    kind: "discord",
    name: "chat-ops",
    enabled: true,
    subscriptions: ["approved", "available"],
    problem_reports: false,
    health_alerts: false,
    subject_template: "",
    body_template: "",
    allow_insecure: false,
    allow_private: false,
    credentials: { ...blankCredentials, url_set: true },
    consecutive_failures: 4,
    created_at: "2026-09-20T10:00:00Z",
    updated_at: "2026-09-23T10:00:00Z",
  },
  {
    id: CHANNEL_WEBHOOK_ID,
    kind: "webhook",
    name: "ops-hooks",
    enabled: true,
    subscriptions: ["created", "approved", "declined", "available", "failed"],
    problem_reports: true,
    health_alerts: true,
    subject_template: "",
    body_template: "{{.Title}} is {{.Status}}",
    allow_insecure: false,
    allow_private: true,
    credentials: {
      ...blankCredentials,
      url_set: true,
      shared_secret_set: true,
    },
    consecutive_failures: 0,
    created_at: "2026-09-20T10:00:00Z",
    updated_at: "2026-09-20T10:00:00Z",
  },
];

export const mockDeliveries: readonly Delivery[] = [
  {
    id: "9a1b2c3d-0000-4000-8000-0000000000a1",
    event_type: "available",
    request_id: "6c5f0f8a-0000-4000-8000-000000000001",
    status: "sent",
    attempts: 1,
    last_error: "",
    next_attempt_at: "2026-09-23T09:00:00Z",
    sent_at: "2026-09-23T09:00:02Z",
    created_at: "2026-09-23T09:00:00Z",
    updated_at: "2026-09-23T09:00:02Z",
  },
  {
    id: "9a1b2c3d-0000-4000-8000-0000000000a2",
    event_type: "approved",
    request_id: "6c5f0f8a-0000-4000-8000-000000000002",
    status: "failed",
    attempts: 8,
    last_error: "destination answered 500",
    next_attempt_at: "2026-09-22T09:00:00Z",
    created_at: "2026-09-22T08:00:00Z",
    updated_at: "2026-09-22T09:00:00Z",
  },
];

let notificationChannels: NotificationChannel[] = [...mockNotificationChannels];
let deliveries: Readonly<Record<string, readonly Delivery[]>> = {
  [CHANNEL_WEBHOOK_ID]: mockDeliveries,
};
let registeredChannels = 0;

export function resetMockNotifications(): void {
  notificationChannels = [...mockNotificationChannels];
  deliveries = { [CHANNEL_WEBHOOK_ID]: mockDeliveries };
  registeredChannels = 0;
}

const channelsQuerySchema = pageQuerySchema(MAX_CHANNEL_CURSOR_LENGTH);

function channelDestinationHost(input: ChannelRequest): string | undefined {
  const url = input.webhook?.url ?? input.discord?.webhook_url;
  if (url !== undefined) {
    return new URL(url).hostname;
  }
  return input.email?.smtp_host;
}

function channelTransportMismatch(input: ChannelRequest): boolean {
  const part = input.webhook ?? input.discord;
  const url = input.webhook?.url ?? input.discord?.webhook_url;
  if (part === undefined || url === undefined) {
    return false;
  }
  return url.startsWith("http://") && !part.allow_insecure;
}

function channelFromInput(
  input: ChannelRequest,
  existing: NotificationChannel | undefined,
  id: string,
): NotificationChannel {
  const kept =
    existing?.kind === input.kind ? existing.credentials : blankCredentials;
  const email = input.email;
  return {
    id,
    kind: input.kind,
    name: input.name,
    enabled: input.enabled,
    subscriptions: input.subscriptions,
    problem_reports: input.problem_reports ?? false,
    health_alerts: input.health_alerts ?? false,
    subject_template: input.subject_template,
    body_template: input.body_template,
    allow_insecure:
      input.webhook?.allow_insecure ?? input.discord?.allow_insecure ?? false,
    allow_private:
      input.webhook?.allow_private ??
      input.discord?.allow_private ??
      email?.allow_private ??
      false,
    ...(email === undefined
      ? {}
      : {
          smtp_host: email.smtp_host,
          smtp_port: email.smtp_port,
          tls_mode: email.tls_mode,
          auth_mode: email.auth_mode,
          username: email.username,
          from_address: email.from_address,
          from_name: email.from_name,
          recipients: email.recipients,
        }),
    credentials: {
      url_set:
        input.webhook?.url !== undefined ||
        input.discord?.webhook_url !== undefined ||
        kept.url_set,
      shared_secret_set:
        input.webhook?.shared_secret !== undefined || kept.shared_secret_set,
      password_set: email?.password !== undefined || kept.password_set,
    },
    consecutive_failures: 0,
    created_at: existing?.created_at ?? "2026-09-23T12:00:00Z",
    updated_at: "2026-09-23T12:00:00Z",
  };
}

async function saveChannel(
  request: Request,
  existing: NotificationChannel | undefined,
) {
  if (!sendsJson(request)) {
    return envelope(415, "unsupported_media_type", "expected JSON");
  }
  const input = channelRequestSchema.safeParse(await request.json());
  if (!input.success || channelTransportMismatch(input.data)) {
    return envelope(422, "validation_failed", "invalid notification channel");
  }
  if (
    input.data.subscriptions.includes("playback.session_started") &&
    !granted.includes("stats.read.all")
  ) {
    return envelope(403, "permission_not_held", "not held");
  }
  const name = input.data.name.toLowerCase();
  if (
    notificationChannels.some(
      (channel) =>
        channel.id !== existing?.id && channel.name.toLowerCase() === name,
    )
  ) {
    return envelope(409, "already_exists", "a channel uses that name");
  }
  if (channelDestinationHost(input.data) === UNREACHABLE_CHANNEL_HOST) {
    return envelope(502, "notification_channel_failure", "probe failed");
  }
  let id = existing?.id;
  if (id === undefined) {
    registeredChannels += 1;
    id = `9a1b2c3d-0000-4000-8000-0000000001${String(registeredChannels).padStart(2, "0")}`;
  }
  const channel = channelFromInput(input.data, existing, id);
  notificationChannels = [
    ...notificationChannels.filter((candidate) => candidate.id !== id),
    channel,
  ].sort((a, b) => a.name.localeCompare(b.name, "en"));
  return HttpResponse.json(channel, {
    status: existing === undefined ? 201 : 200,
  });
}

function channelById(
  id: string | readonly string[] | undefined,
): NotificationChannel | undefined {
  if (typeof id !== "string" || !z.uuid().safeParse(id).success) {
    return undefined;
  }
  return notificationChannels.find((channel) => channel.id === id);
}

function removeChannel(id: string | readonly string[] | undefined) {
  const channel = channelById(id);
  if (channel === undefined) {
    return envelope(404, "not_found", "notification channel not found");
  }
  notificationChannels = notificationChannels.filter(
    (candidate) => candidate.id !== channel.id,
  );
  return new HttpResponse(null, { status: 204 });
}

function testChannel(id: string | readonly string[] | undefined) {
  const channel = channelById(id);
  if (channel === undefined) {
    return envelope(404, "not_found", "notification channel not found");
  }
  if (channel.consecutive_failures > 0) {
    return envelope(502, "notification_channel_failure", "test send failed");
  }
  const delivery: Delivery = {
    id: `9a1b2c3d-0000-4000-8000-0000000000b${String((deliveries[channel.id] ?? []).length)}`,
    event_type: "created",
    request_id: "6c5f0f8a-0000-4000-8000-0000000000ff",
    status: "sent",
    attempts: 1,
    last_error: "",
    next_attempt_at: "2026-09-23T12:00:00Z",
    sent_at: "2026-09-23T12:00:01Z",
    created_at: "2026-09-23T12:00:00Z",
    updated_at: "2026-09-23T12:00:01Z",
  };
  deliveries = {
    ...deliveries,
    [channel.id]: [delivery, ...(deliveries[channel.id] ?? [])],
  };
  return HttpResponse.json({ outcome: "sent" });
}

function channelDeliveries(
  url: URL,
  id: string | readonly string[] | undefined,
) {
  const channel = channelById(id);
  if (channel === undefined) {
    return envelope(404, "not_found", "notification channel not found");
  }
  return pagedItems(url, channelsQuerySchema, deliveries[channel.id] ?? []);
}

const notificationHandlers = [
  http.get(
    "*/api/v1/notification-channels",
    jsonApi(
      ({ request }) =>
        permissionDenial("admin.settings") ??
        pagedItems(
          new URL(request.url),
          channelsQuerySchema,
          notificationChannels,
        ),
    ),
  ),
  http.post(
    "*/api/v1/notification-channels",
    jsonApi(
      async ({ request }) =>
        permissionDenial("admin.settings") ??
        (await saveChannel(request, undefined)),
    ),
  ),
  http.put(
    "*/api/v1/notification-channels/:id",
    jsonApi(async ({ request, params }) => {
      const denial = permissionDenial("admin.settings");
      if (denial !== undefined) {
        return denial;
      }
      const existing = channelById(params.id);
      if (existing === undefined) {
        return envelope(404, "not_found", "notification channel not found");
      }
      return saveChannel(request, existing);
    }),
  ),
  http.delete(
    "*/api/v1/notification-channels/:id",
    jsonApi(
      ({ params }) =>
        permissionDenial("admin.settings") ?? removeChannel(params.id),
    ),
  ),
  http.post(
    "*/api/v1/notification-channels/:id/test",
    jsonApi(
      ({ params }) =>
        permissionDenial("admin.settings") ?? testChannel(params.id),
    ),
  ),
  http.get(
    "*/api/v1/notification-channels/:id/deliveries",
    jsonApi(
      ({ request, params }) =>
        permissionDenial("admin.settings") ??
        channelDeliveries(new URL(request.url), params.id),
    ),
  ),
];

function mockImageLabel(
  known: Pick<Watch, "series_name" | "item_name"> | undefined,
  itemId: string,
): string {
  if (known === undefined) {
    return itemId.slice(0, 12);
  }
  const name = known.series_name === "" ? known.item_name : known.series_name;
  return (name === "" ? itemId : name).slice(0, 12);
}

// ---- discover rows (requests.create or requests.read.own)

const DISCOVER_PAGE_SIZE = 20;

function discoverDenial() {
  return permissionDenial("requests.create") === undefined ||
    permissionDenial("requests.read.own") === undefined
    ? undefined
    : permissionDenial("requests.create");
}

function requestStateFor(
  kind: string,
  providerId: string,
): MetadataRequestState {
  const own = requests.find(
    (request) =>
      request.kind === kind &&
      request.provider_id === providerId &&
      request.requester_account_id === mockAccount.id &&
      request.status !== "cancelled",
  );
  return own === undefined || own.status === "cancelled" ? "none" : own.status;
}

function discoverPage(url: URL, kind: "movie" | "series" | undefined) {
  const cursor = url.searchParams.get("cursor");
  if (cursor !== null && !/^([1-9]|1[0-9]|20)$/.test(cursor)) {
    return envelope(422, "validation_failed", "invalid cursor");
  }
  const page = cursor === null ? 1 : Number(cursor);
  // The catalogue plus titles this account has requested, declined,
  // processing, and available, so a row can show each request state.
  const requested = (
    providerId: string,
    title: string,
    year: number,
    posterPath: string,
  ) => ({
    kind: "movie" as const,
    provider: "tmdb" as const,
    provider_id: providerId,
    title,
    year,
    overview: "",
    poster_path: posterPath,
    backdrop_path: "/backdrop.jpg",
  });
  const pool = [
    ...mockCatalogue,
    requested("1124", "The Prestige", 2006, ""),
    requested("603", "The Matrix", 1999, "/matrix.jpg"),
    requested("27205", "Inception", 2010, "/inception.jpg"),
  ].filter((title) => kind === undefined || title.kind === kind);
  // Repeat the small catalogue so rows have enough tiles to scroll and page.
  const items = Array.from({ length: DISCOVER_PAGE_SIZE }, (_, index) => {
    const source =
      pool[(index + (page - 1) * DISCOVER_PAGE_SIZE) % pool.length];
    if (source === undefined) {
      return undefined;
    }
    const providerId =
      page === 1 && index < pool.length
        ? source.provider_id
        : `${source.provider_id}${String(page)}${String(index)}`;
    return {
      ...source,
      provider_id: providerId,
      ...mockTitleStates(source.kind, providerId),
    };
  }).filter((item) => item !== undefined);
  return HttpResponse.json({
    items,
    next_cursor: page >= 3 ? "" : String(page + 1),
  });
}

const MOCK_MOVIE_GENRES = [
  { id: 28, name: "Action" },
  { id: 12, name: "Adventure" },
  { id: 16, name: "Animation" },
  { id: 35, name: "Comedy" },
  { id: 80, name: "Crime" },
  { id: 99, name: "Documentary" },
  { id: 18, name: "Drama" },
  { id: 10751, name: "Family" },
  { id: 14, name: "Fantasy" },
  { id: 27, name: "Horror" },
  { id: 878, name: "Science Fiction" },
  { id: 53, name: "Thriller" },
];

const MOCK_SERIES_GENRES = [
  { id: 10759, name: "Action & Adventure" },
  { id: 16, name: "Animation" },
  { id: 35, name: "Comedy" },
  { id: 80, name: "Crime" },
  { id: 99, name: "Documentary" },
  { id: 18, name: "Drama" },
  { id: 10762, name: "Kids" },
  { id: 9648, name: "Mystery" },
  { id: 10765, name: "Sci-Fi & Fantasy" },
  { id: 37, name: "Western" },
];

// The filtered rows: a genre of either kind, a studio's movies, or a
// network's series, each with a canonical decimal identifier.
const FILTERED_DISCOVER_KINDS: Readonly<Record<string, "movie" | "series">> = {
  "movies/genres": "movie",
  "series/genres": "series",
  "movies/studios": "movie",
  "series/networks": "series",
};

function filteredDiscoverPage(request: Request, params: PathParams) {
  const kind =
    FILTERED_DISCOVER_KINDS[`${String(params.kind)}/${String(params.filter)}`];
  if (kind === undefined) {
    return envelope(404, "not_found", "route not found");
  }
  if (!/^[1-9][0-9]{0,9}$/.test(String(params.id))) {
    return envelope(422, "validation_failed", "invalid id");
  }
  return discoverPage(new URL(request.url), kind);
}

const discoverHandlers = [
  ...createDiscoveryHandlers({
    jsonApi,
    envelope,
    denial: discoverDenial,
    titleStates: mockTitleStates,
  }),
  http.get(
    "*/api/v1/metadata/discover/:kind/:filter/:id",
    jsonApi(
      ({ request, params }) =>
        discoverDenial() ?? filteredDiscoverPage(request, params),
    ),
  ),
  http.get(
    "*/api/v1/metadata/genres",
    jsonApi(({ request }) => {
      const denial = discoverDenial();
      if (denial !== undefined) {
        return denial;
      }
      const kind = new URL(request.url).searchParams.get("kind");
      if (kind !== "movie" && kind !== "series") {
        return envelope(422, "validation_failed", "invalid kind");
      }
      return HttpResponse.json({
        items: kind === "movie" ? MOCK_MOVIE_GENRES : MOCK_SERIES_GENRES,
      });
    }),
  ),
  http.get(
    "*/api/v1/metadata/discover/trending",
    jsonApi(
      ({ request }) =>
        discoverDenial() ?? discoverPage(new URL(request.url), undefined),
    ),
  ),
  http.get(
    "*/api/v1/metadata/discover/movies/popular",
    jsonApi(
      ({ request }) =>
        discoverDenial() ?? discoverPage(new URL(request.url), "movie"),
    ),
  ),
  http.get(
    "*/api/v1/metadata/discover/series/popular",
    jsonApi(
      ({ request }) =>
        discoverDenial() ?? discoverPage(new URL(request.url), "series"),
    ),
  ),
  http.get(
    "*/api/v1/metadata/discover/movies/upcoming",
    jsonApi(
      ({ request }) =>
        discoverDenial() ?? discoverPage(new URL(request.url), "movie"),
    ),
  ),
  http.get(
    "*/api/v1/metadata/discover/series/upcoming",
    jsonApi(
      ({ request }) =>
        discoverDenial() ?? discoverPage(new URL(request.url), "series"),
    ),
  ),
];

// ---- imports (admin.settings)

export const IMPORT_RUNNING_ID = "9c1d2e3f-0000-4000-8000-000000000001";
export const IMPORT_DONE_ID = "9c1d2e3f-0000-4000-8000-000000000002";

export const mockImports: readonly ImportJob[] = [
  {
    id: IMPORT_RUNNING_ID,
    media_server_id: LIVING_ROOM,
    source: "bloom_export",
    state: "running",
    read: 1_500,
    imported: 1_420,
    skipped: 20,
    duplicate: 60,
    last_error: "",
    requested_by: mockAccount.id,
    created_at: "2026-09-27T14:00:00Z",
    started_at: "2026-09-27T14:00:05Z",
    updated_at: "2026-09-27T14:02:00Z",
  },
  {
    id: IMPORT_DONE_ID,
    media_server_id: CABIN,
    source: "playback_reporting",
    state: "completed",
    read: 8_213,
    imported: 8_100,
    skipped: 13,
    duplicate: 100,
    last_error: "",
    requested_by: mockAccount.id,
    created_at: "2026-09-26T09:00:00Z",
    started_at: "2026-09-26T09:00:04Z",
    finished_at: "2026-09-26T09:07:41Z",
    updated_at: "2026-09-26T09:07:41Z",
  },
];

let importJobs: ImportJob[] = [...mockImports];

export function resetMockImports(): void {
  importJobs = [...mockImports];
}

const importsQuerySchema = pageQuerySchema(256);

async function createImport(request: Request) {
  let mediaServerId: unknown;
  let source: unknown;
  let file: unknown;
  if (sendsJson(request)) {
    const body: unknown = await request.json();
    if (typeof body !== "object" || body === null) {
      return envelope(422, "validation_failed", "invalid body");
    }
    mediaServerId = (body as Record<string, unknown>).media_server_id;
    source = (body as Record<string, unknown>).source;
  } else if (
    request.headers.get("content-type")?.includes("multipart/form-data") ===
    true
  ) {
    const form = await request.formData();
    mediaServerId = form.get("media_server_id");
    source = form.get("source");
    file = form.get("file");
  } else {
    return envelope(
      415,
      "unsupported_media_type",
      "expected JSON or multipart",
    );
  }
  if (
    source !== "playback_reporting" &&
    source !== "bloom_export" &&
    source !== "statistics_backup"
  ) {
    return envelope(422, "validation_failed", "invalid source");
  }
  if (
    typeof mediaServerId !== "string" ||
    !z.uuid().safeParse(mediaServerId).success
  ) {
    return envelope(422, "validation_failed", "invalid media_server_id");
  }
  if (source !== "playback_reporting" && !(file instanceof File)) {
    return envelope(422, "validation_failed", "file required");
  }
  if (
    importJobs.some(
      (job) =>
        job.media_server_id === mediaServerId &&
        job.source === source &&
        (job.state === "pending" || job.state === "running"),
    )
  ) {
    return envelope(409, "import_in_progress", "an import is already active");
  }
  const job: ImportJob = {
    id: `9c1d2e3f-0000-4000-8000-${String(importJobs.length + 1).padStart(12, "0")}`,
    media_server_id: mediaServerId,
    source,
    state: "pending",
    read: 0,
    imported: 0,
    skipped: 0,
    duplicate: 0,
    last_error: "",
    requested_by: mockAccount.id,
    created_at: "2026-09-27T15:00:00Z",
    updated_at: "2026-09-27T15:00:00Z",
  };
  importJobs = [job, ...importJobs];
  return HttpResponse.json(job, { status: 201 });
}

const importHandlers = [
  http.get(
    "*/api/v1/imports",
    jsonApi(
      ({ request }) =>
        mediaServerDenial() ??
        pagedItems(new URL(request.url), importsQuerySchema, importJobs),
    ),
  ),
  http.post(
    "*/api/v1/imports",
    jsonApi(({ request }) => mediaServerDenial() ?? createImport(request)),
  ),
  http.get(
    "*/api/v1/imports/:id",
    jsonApi(({ params }) => {
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      const job = importJobs.find((candidate) => candidate.id === params.id);
      return job === undefined
        ? envelope(404, "not_found", "import not found")
        : HttpResponse.json(job);
    }),
  ),
  http.post(
    "*/api/v1/imports/:id/cancel",
    jsonApi(({ params }) => {
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      const job = importJobs.find((candidate) => candidate.id === params.id);
      if (job === undefined) {
        return envelope(404, "not_found", "import not found");
      }
      const cancelled: ImportJob = {
        ...job,
        state: "cancelled",
        finished_at: "2026-09-27T15:01:00Z",
        updated_at: "2026-09-27T15:01:00Z",
      };
      importJobs = importJobs.map((candidate) =>
        candidate.id === job.id ? cancelled : candidate,
      );
      return HttpResponse.json(cancelled);
    }),
  ),
  http.get("*/api/v1/exports/activity", () => {
    const denied = playbackDenial();
    return (
      denied ??
      new HttpResponse('\uFEFF"started_at","person","title"\r\n', {
        headers: {
          "Content-Type": "text/csv; charset=utf-8",
          "Content-Disposition":
            'attachment; filename="bloom-activity-2026-09-24.csv"',
        },
      })
    );
  }),
  http.get("*/api/v1/exports/watches", () => {
    const denied = mediaServerDenial() ?? permissionDenial("stats.read.all");
    if (denied !== undefined) {
      return denied;
    }
    const lines = mockPlaybackHistory.map((watch) => JSON.stringify(watch));
    return new HttpResponse(`${lines.join("\n")}\n`, {
      status: 200,
      headers: { "Content-Type": "application/x-ndjson" },
    });
  }),
];

// ---- library catalog (stats.read.all; sync needs admin.settings)

const mockLibrariesByServer: Readonly<
  Record<string, readonly { id: string; name: string; type: string }[]>
> = {
  [CABIN]: [
    { id: "lib-movies", name: "Movies", type: "movies" },
    { id: "lib-shows", name: "Shows", type: "tvshows" },
  ],
  [LIVING_ROOM]: [{ id: "lib-shows", name: "Shows", type: "tvshows" }],
};

function catalogItem(
  patch: Partial<CatalogItem> &
    Pick<CatalogItem, "item_id" | "name" | "item_type" | "library_id">,
): CatalogItem {
  return {
    media_server_id: CABIN,
    parent_id: patch.library_id,
    series_id: "",
    series_name: "",
    season_id: "",
    genres: [],
    primary_image_tag: "tag",
    archived: false,
    first_seen_at: "2026-09-01T00:00:00Z",
    last_seen_at: "2026-09-27T00:00:00Z",
    updated_at: "2026-09-27T00:00:00Z",
    plays: 0,
    watch_seconds: 0,
    unique_users: 0,
    ...patch,
  };
}

export const mockCatalogItems: readonly CatalogItem[] = [
  catalogItem({
    item_id: "i-4",
    name: "Ronin",
    item_type: "Movie",
    library_id: "lib-movies",
    production_year: 1998,
    runtime_ms: 7_320_000,
    premiere_date: "1998-09-25T00:00:00Z",
    date_created: "2026-09-20T10:00:00Z",
    community_rating: 7.2,
    genres: ["Action", "Thriller"],
    plays: 6,
    watch_seconds: 39_600,
    unique_users: 1,
    first_played_at: "2026-09-21T20:00:00Z",
    last_played_at: "2026-09-22T22:02:00Z",
  }),
  catalogItem({
    item_id: "i-9",
    name: "Heat",
    item_type: "Movie",
    library_id: "lib-movies",
    production_year: 1995,
    runtime_ms: 10_200_000,
    date_created: "2026-09-10T10:00:00Z",
    genres: ["Crime", "Drama"],
    plays: 3,
    watch_seconds: 28_800,
    unique_users: 2,
    last_played_at: "2026-09-20T21:00:00Z",
  }),
  catalogItem({
    item_id: "i-11",
    name: "Dune",
    item_type: "Movie",
    library_id: "lib-movies",
    production_year: 2021,
    date_created: "2026-09-26T10:00:00Z",
    genres: ["Science Fiction"],
  }),
  catalogItem({
    item_id: "s-1",
    name: "The Arrival",
    item_type: "Series",
    library_id: "lib-shows",
    production_year: 2021,
    date_created: "2026-09-05T10:00:00Z",
    genres: ["Drama"],
    plays: 14,
    watch_seconds: 36_120,
    unique_users: 2,
    last_played_at: "2026-09-23T21:44:00Z",
  }),
  catalogItem({
    item_id: "e-1",
    name: "Pilot",
    item_type: "Episode",
    library_id: "lib-shows",
    parent_id: "se-1",
    series_id: "s-1",
    series_name: "The Arrival",
    season_id: "se-1",
    season_number: 1,
    index_number: 1,
    runtime_ms: 2_700_000,
    date_created: "2026-09-05T10:00:00Z",
    plays: 5,
    watch_seconds: 12_000,
    unique_users: 2,
    last_played_at: "2026-09-23T21:44:00Z",
  }),
  catalogItem({
    item_id: "e-2",
    name: "Landfall",
    item_type: "Episode",
    library_id: "lib-shows",
    parent_id: "se-1",
    series_id: "s-1",
    series_name: "The Arrival",
    season_id: "se-1",
    season_number: 1,
    index_number: 2,
    runtime_ms: 2_640_000,
    plays: 9,
    watch_seconds: 24_120,
    unique_users: 1,
    last_played_at: "2026-09-22T21:10:00Z",
  }),
  catalogItem({
    item_id: "e-3",
    name: "Undertow",
    item_type: "Episode",
    library_id: "lib-shows",
    parent_id: "se-2",
    series_id: "s-1",
    series_name: "The Arrival",
    season_id: "se-2",
    season_number: 2,
    index_number: 1,
    runtime_ms: 2_700_000,
  }),
  catalogItem({
    item_id: "se-1",
    name: "Season 1",
    item_type: "Season",
    library_id: "lib-shows",
    parent_id: "s-1",
    series_id: "s-1",
    series_name: "The Arrival",
    index_number: 1,
    plays: 14,
    watch_seconds: 36_120,
    unique_users: 2,
    last_played_at: "2026-09-23T21:44:00Z",
  }),
  catalogItem({
    item_id: "se-2",
    name: "Season 2",
    item_type: "Season",
    library_id: "lib-shows",
    parent_id: "s-1",
    series_id: "s-1",
    series_name: "The Arrival",
    index_number: 2,
  }),
  catalogItem({
    item_id: "s-2",
    name: "Old Harbor",
    item_type: "Series",
    library_id: "lib-shows",
    production_year: 2014,
    plays: 3,
    watch_seconds: 8_100,
    unique_users: 1,
    last_played_at: "2026-06-15T20:00:00Z",
  }),
  catalogItem({
    item_id: "i-30",
    name: "Night Train",
    item_type: "Movie",
    library_id: "lib-movies",
    production_year: 1959,
    archived: true,
    plays: 1,
    watch_seconds: 5_400,
    unique_users: 1,
    last_played_at: "2026-05-02T20:00:00Z",
  }),
];

// The mock's clock for "not played in N days".
const MOCK_CATALOG_NOW = Date.parse("2026-09-28T00:00:00Z");
const NOT_TITLES: readonly string[] = [
  "Season",
  "Episode",
  "Audio",
  "MusicArtist",
  "Folder",
];

function inScope(url: URL, item: CatalogItem): boolean {
  return (
    url.searchParams.get("scope") !== "titles" ||
    !NOT_TITLES.includes(item.item_type)
  );
}

function staleCatalogItems(url: URL, libraryId: string): CatalogItem[] {
  const days = Number(url.searchParams.get("days") ?? "90");
  const before = MOCK_CATALOG_NOW - days * 86_400_000;
  return mockCatalogItems.filter(
    (item) =>
      item.library_id === libraryId &&
      !item.archived &&
      inScope(url, item) &&
      (item.last_played_at === undefined ||
        Date.parse(item.last_played_at) < before),
  );
}

function catalogChildren(parentId: string): CatalogItem[] {
  return mockCatalogItems
    .filter((item) =>
      item.item_type === "Season"
        ? item.series_id === parentId
        : item.season_id === parentId,
    )
    .sort((a, b) => (a.index_number ?? 0) - (b.index_number ?? 0));
}

function catalogDenial() {
  return statsDenial();
}

function catalogSummary(serverId: string) {
  const libraries = mockLibrariesByServer[serverId] ?? [];
  return libraries.map((library) => {
    const items = mockCatalogItems.filter(
      (item) =>
        item.library_id === library.id &&
        item.media_server_id === serverId &&
        !item.archived,
    );
    const types = new Map<
      string,
      { items: number; plays: number; watch_seconds: number }
    >();
    for (const item of items) {
      const entry = types.get(item.item_type) ?? {
        items: 0,
        plays: 0,
        watch_seconds: 0,
      };
      entry.items += 1;
      // The server counts a play on the item watched, so a library's total
      // does not count an episode again for its season and series.
      if (item.item_type !== "Series" && item.item_type !== "Season") {
        entry.plays += item.plays;
        entry.watch_seconds += item.watch_seconds;
      }
      types.set(item.item_type, entry);
    }
    return {
      library_id: library.id,
      types: [...types.entries()].map(([item_type, entry]) => ({
        item_type,
        ...entry,
      })),
      unique_users: Math.max(0, ...items.map((item) => item.unique_users)),
      ...latestPlay(items),
    };
  });
}

function latestPlay(
  items: readonly CatalogItem[],
): Pick<CatalogItem, "last_played_at"> {
  const last = items
    .flatMap((item) => item.last_played_at ?? [])
    .sort()
    .at(-1);
  return last === undefined ? {} : { last_played_at: last };
}

// Cursors are the offset of the next page, as the other mocks do.
function catalogPage(url: URL, items: readonly unknown[]) {
  const limit = Number(url.searchParams.get("limit") ?? "50");
  const cursor = url.searchParams.get("cursor");
  const offset = cursor === null ? 0 : Number(cursor.replace("offset:", ""));
  if (
    !Number.isInteger(limit) ||
    limit < 1 ||
    limit > 100 ||
    !Number.isInteger(offset) ||
    offset < 0
  ) {
    return envelope(422, "validation_failed", "invalid page");
  }
  const next = offset + limit;
  return HttpResponse.json({
    items: items.slice(offset, next),
    limit,
    next_cursor: next < items.length ? `offset:${String(next)}` : "",
  });
}

function sortedCatalogItems(url: URL, libraryId: string): CatalogItem[] {
  const sort = url.searchParams.get("sort") ?? "name";
  const order = url.searchParams.get("order") ?? "asc";
  const itemType = url.searchParams.get("item_type");
  const name = (url.searchParams.get("q") ?? "").toLowerCase();
  const archived = url.searchParams.get("archived") === "true";
  const items = mockCatalogItems.filter(
    (item) =>
      item.library_id === libraryId &&
      item.archived === archived &&
      item.name.toLowerCase().includes(name) &&
      (itemType === null ? inScope(url, item) : item.item_type === itemType),
  );
  const key = (item: CatalogItem): string | number => {
    switch (sort) {
      case "plays":
        return item.plays;
      case "watch_time":
        return item.watch_seconds;
      case "date_added":
        return item.date_created ?? "";
      case "premiere_date":
        return item.premiere_date ?? "";
      case "last_played":
        return item.last_played_at ?? "";
      default:
        return item.name;
    }
  };
  const sorted = [...items].sort((a, b) =>
    key(a) < key(b) ? -1 : key(a) > key(b) ? 1 : 0,
  );
  return order === "desc" ? sorted.reverse() : sorted;
}

let catalogSyncQueued = false;

export function resetMockCatalog(): void {
  catalogSyncQueued = false;
}

// ---- recently added (requests.create or requests.read.own)

// The library's newest movies and series: the catalog's own, then enough
// more for the home page's row to scroll.
const MOCK_RECENT_EXTRAS: readonly (readonly [
  string,
  "movie" | "series",
  number,
])[] = [
  ["Arrival", "movie", 2016],
  ["Severance", "series", 2022],
  ["Oppenheimer", "movie", 2023],
  ["Andor", "series", 2022],
  ["Past Lives", "movie", 2023],
  ["The Bear", "series", 2022],
  ["Blade Runner 2049", "movie", 2017],
  ["Shōgun", "series", 2024],
  ["Sicario", "movie", 2015],
  ["Slow Horses", "series", 2022],
  ["Prisoners", "movie", 2013],
  ["Dark", "series", 2017],
];

// TMDB IDs the mock media server reports for its catalog titles. A title
// without one, like a home movie, falls back to a search or its item page.
const MOCK_RECENT_TMDB_IDS: Readonly<Record<string, number>> = {
  "The Arrival": 1396,
};

export const mockRecentlyAdded = [
  ...mockCatalogItems
    .filter(
      (item) =>
        !item.archived &&
        (item.item_type === "Movie" || item.item_type === "Series") &&
        item.date_created !== undefined,
    )
    .map((item) => ({
      media_server_id: item.media_server_id,
      item_id: item.item_id,
      kind:
        item.item_type === "Movie" ? ("movie" as const) : ("series" as const),
      title: item.name,
      year: item.production_year ?? 0,
      tmdb_id: MOCK_RECENT_TMDB_IDS[item.name] ?? 0,
      added_at: item.date_created ?? "",
    })),
  ...MOCK_RECENT_EXTRAS.map(([title, kind, year], index) => ({
    media_server_id: CABIN,
    item_id: `ra-${String(index + 1)}`,
    kind,
    title,
    year,
    tmdb_id: 0,
    added_at: `2026-08-${String(28 - index).padStart(2, "0")}T10:00:00Z`,
  })),
].sort((left, right) => right.added_at.localeCompare(left.added_at));

const recentlyAddedHandlers = [
  http.get(
    "*/api/v1/library/recently-added",
    jsonApi(({ request }) => {
      const denial = anyPermissionDenial([
        "requests.create",
        "requests.read.own",
      ]);
      if (denial !== undefined) {
        return denial;
      }
      const raw = new URL(request.url).searchParams.get("limit") ?? "20";
      if (!/^([1-9]|[1-3][0-9]|40)$/.test(raw)) {
        return envelope(422, "validation_failed", "invalid limit");
      }
      return HttpResponse.json({
        items: mockRecentlyAdded.slice(0, Number(raw)),
      });
    }),
  ),
];

const catalogHandlers = [
  http.get(
    "*/api/v1/media-servers/:id/libraries",
    jsonApi(({ params }) => {
      // The server guards this route with admin.settings.
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      return HttpResponse.json({
        items: mockLibrariesByServer[String(params.id)] ?? [],
      });
    }),
  ),
  http.get(
    "*/api/v1/media-servers/:id/libraries/catalog",
    jsonApi(
      ({ params }) =>
        catalogDenial() ??
        HttpResponse.json({ items: catalogSummary(String(params.id)) }),
    ),
  ),
  http.get(
    "*/api/v1/media-servers/:id/libraries/:libraryId/items",
    jsonApi(({ params, request }) => {
      const url = new URL(request.url);
      return (
        catalogDenial() ??
        catalogPage(url, sortedCatalogItems(url, String(params.libraryId)))
      );
    }),
  ),
  http.get(
    "*/api/v1/media-servers/:id/libraries/:libraryId/recent",
    jsonApi(
      ({ params }) =>
        catalogDenial() ??
        HttpResponse.json({
          items: mockCatalogItems
            .filter(
              (item) => item.library_id === params.libraryId && !item.archived,
            )
            .sort((a, b) =>
              (b.date_created ?? "").localeCompare(a.date_created ?? ""),
            )
            .slice(0, 20),
          limit: 20,
          next_cursor: "",
        }),
    ),
  ),
  http.get(
    "*/api/v1/media-servers/:id/libraries/:libraryId/genres",
    jsonApi(({ params }) => {
      const denied = catalogDenial();
      if (denied !== undefined) {
        return denied;
      }
      const totals = new Map<
        string,
        { items: number; plays: number; watch_seconds: number }
      >();
      for (const item of mockCatalogItems.filter(
        (i) => i.library_id === params.libraryId && !i.archived,
      )) {
        for (const genre of item.genres) {
          const entry = totals.get(genre) ?? {
            items: 0,
            plays: 0,
            watch_seconds: 0,
          };
          entry.items += 1;
          entry.plays += item.plays;
          entry.watch_seconds += item.watch_seconds;
          totals.set(genre, entry);
        }
      }
      return HttpResponse.json({
        items: [...totals.entries()].map(([genre, entry]) => ({
          genre,
          ...entry,
        })),
      });
    }),
  ),
  http.get(
    "*/api/v1/media-servers/:id/libraries/:libraryId/growth",
    jsonApi(
      ({ request }) =>
        catalogDenial() ??
        statsReport(new URL(request.url), (window) => {
          const dates = statsDailyItems(window).map((item) => item.date);
          // The last third of the window is from after the upgrade.
          const recorded = Math.floor((dates.length * 2) / 3);
          return {
            window,
            recorded_from: `${dates[recorded] ?? ""}T12:00:00Z`,
            items: dates.map((date, index) => ({
              date,
              total: index < recorded ? null : 40 + index - recorded,
              added: index === recorded ? 0 : 1,
              removed: index < recorded ? null : 0,
            })),
          };
        }),
    ),
  ),
  http.get(
    "*/api/v1/media-servers/:id/libraries/:libraryId/stale",
    jsonApi(({ params, request }) => {
      const url = new URL(request.url);
      return (
        catalogDenial() ??
        catalogPage(url, staleCatalogItems(url, String(params.libraryId)))
      );
    }),
  ),
  http.get(
    "*/api/v1/media-servers/:id/items/:itemId",
    jsonApi(({ params }) => {
      const denied = catalogDenial();
      if (denied !== undefined) {
        return denied;
      }
      const item = mockCatalogItems.find(
        (candidate) => candidate.item_id === params.itemId,
      );
      if (item === undefined) {
        return envelope(404, "not_found", "item not found");
      }
      const children =
        item.item_type === "Series"
          ? [
              { item_type: "Season", items: 2 },
              { item_type: "Episode", items: 3 },
            ]
          : [];
      return HttpResponse.json({
        item,
        children,
        watch_links: item.archived ? [] : [MOCK_PUBLIC_LINK],
      });
    }),
  ),
  http.get(
    "*/api/v1/media-servers/:id/items/:itemId/children",
    jsonApi(
      ({ params, request }) =>
        catalogDenial() ??
        catalogPage(
          new URL(request.url),
          catalogChildren(String(params.itemId)),
        ),
    ),
  ),
  http.get(
    "*/api/v1/media-servers/:id/items/:itemId/history",
    jsonApi(({ params, request }) => {
      const denied = catalogDenial();
      if (denied !== undefined) {
        return denied;
      }
      const watches = mockPlaybackHistory.filter(
        (watch) =>
          watch.item_id === params.itemId ||
          (watch.series_name === "The Arrival" && params.itemId === "s-1"),
      );
      return catalogPage(new URL(request.url), watches);
    }),
  ),
  http.post(
    "*/api/v1/media-servers/:id/catalog/sync",
    jsonApi(({ params }) => {
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      if (catalogSyncQueued) {
        return envelope(409, "conflict", "a walk is already queued");
      }
      catalogSyncQueued = true;
      return HttpResponse.json(
        { media_server_id: String(params.id), state: "pending" },
        { status: 202 },
      );
    }),
  ),
];

// Accounts the administrator sees: the signed-in administrator, a member the
// identity provider manages, one with no links, and enough members that the
// default page of 50 needs a second page.
type MockAdminAccount = Omit<AdminAccount, "is_self">;

const VIEWER_ROLE = "8e1c2f7a-0000-4000-8000-0000000000a1";
const REQUESTER_ROLE = "8e1c2f7a-0000-4000-8000-0000000000a2";
const ADMIN_ROLE = "8e1c2f7a-0000-4000-8000-000000000001";

function memberAccount(index: number): MockAdminAccount {
  const ordinal = String(index).padStart(2, "0");
  return {
    id: `7a000000-0000-4000-8000-0000000000${ordinal}`,
    username: `member-${ordinal}`,
    created_at: "2026-09-01T12:00:00Z",
    disabled: false,
    sign_in_method: "local",
    sign_in_methods: ["local"],
    roles: [{ id: VIEWER_ROLE, name: "viewer", source: "manual" }],
    media_users: [],
  };
}

export const mockAdminAccounts: readonly MockAdminAccount[] = [
  {
    id: mockAccount.id,
    username: mockAccount.username,
    created_at: "2026-09-20T09:30:00Z",
    disabled: false,
    sign_in_method: "both",
    sign_in_methods: ["local", "oidc"],
    roles: [{ id: ADMIN_ROLE, name: "admin", source: "manual" }],
    media_users: [
      {
        media_server_id: CABIN,
        media_server_name: "Cabin",
        media_user_id: "jf-admin",
        username: "josh",
        suppressed: false,
        source: "match",
        active: true,
        sign_in_authorized: false,
      },
    ],
  },
  {
    id: "7a000000-0000-4000-8000-0000000000a1",
    username: "alice",
    created_at: "2026-09-22T18:15:00Z",
    disabled: false,
    sign_in_method: "oidc",
    sign_in_methods: ["oidc"],
    roles: [
      { id: VIEWER_ROLE, name: "viewer", source: "oidc" },
      { id: REQUESTER_ROLE, name: "requester", source: "manual" },
    ],
    media_users: [
      {
        media_server_id: CABIN,
        media_server_name: "Cabin",
        media_user_id: "jf-alice",
        username: "alice",
        suppressed: true,
        source: "match",
        active: false,
        sign_in_authorized: false,
      },
    ],
  },
  {
    id: "7a000000-0000-4000-8000-0000000000c1",
    username: "carol",
    created_at: "2026-09-25T08:00:00Z",
    disabled: false,
    sign_in_method: "local",
    sign_in_methods: ["local"],
    roles: [],
    media_users: [],
  },
  ...Array.from({ length: 52 }, (_, index) => memberAccount(index + 1)),
];

const authority = new AuthorityMock({
  envelope,
  denial: (permission) => permissionDenial(permission),
  granted: () => granted,
  selfId: mockAccount.id,
  servers: () => mediaServers,
  initialAccounts: mockAdminAccounts,
  initialRoles: mockRoles,
});

export function resetMockAuthority(): void {
  authority.reset();
}

function accountsDenial() {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("users.manage")) {
    return envelope(403, "forbidden", "missing permission users.manage");
  }
  return undefined;
}

function adminAccountJson(account: MockAdminAccount) {
  return { ...account, is_self: account.id === mockAccount.id };
}

const accountHandlers = [
  http.get(
    "*/api/v1/accounts",
    jsonApi(({ request }) => {
      const denied = accountsDenial();
      if (denied !== undefined) {
        return denied;
      }
      const url = new URL(request.url);
      const search = (url.searchParams.get("q") ?? "").toLowerCase();
      const matching = [...authority.accounts()]
        .filter((account) => account.username.toLowerCase().includes(search))
        .sort((a, b) => a.username.localeCompare(b.username))
        .map(adminAccountJson);
      const limit = Number(url.searchParams.get("limit") ?? "50");
      const cursor = url.searchParams.get("cursor");
      const offset =
        cursor === null ? 0 : Number(cursor.replace("offset:", ""));
      if (!Number.isInteger(limit) || limit < 1 || limit > 100 || offset < 0) {
        return envelope(422, "validation_failed", "invalid page");
      }
      const next = offset + limit;
      return HttpResponse.json({
        items: matching.slice(offset, next),
        next_cursor: next < matching.length ? `offset:${String(next)}` : "",
      });
    }),
  ),
  http.get(
    "*/api/v1/accounts/:id",
    jsonApi(({ params }) => {
      const denied = accountsDenial();
      if (denied !== undefined) {
        return denied;
      }
      const account = authority
        .accounts()
        .find((item) => item.id === params.id);
      if (account === undefined) {
        return envelope(404, "not_found", "no such account");
      }
      return HttpResponse.json(adminAccountJson(account));
    }),
  ),
];

// History rows an administrator removed in this session.
const deletedWatches = new Set<string>();

export function resetMockDeletedWatches(): void {
  deletedWatches.clear();
}

// Stop and message: accepted for a watch that is playing now. The mock keeps
// the card, as the server does until the next poll.
function sessionCommandDenial(id: unknown) {
  if (!signedIn) {
    return envelope(401, "unauthorized", "sign in required");
  }
  if (!granted.includes("admin.settings")) {
    return envelope(403, "forbidden", "missing permission admin.settings");
  }
  if (mockNowPlaying.some((candidate) => candidate.id === id)) {
    return undefined;
  }
  return mockPlaybackHistory.some((candidate) => candidate.id === id)
    ? envelope(409, "session_ended", "playback session ended")
    : envelope(404, "not_found", "watch not found");
}

const sessionControlHandlers = [
  http.post(
    "*/api/v1/playback/watches/delete",
    jsonApi(async ({ request }) => {
      if (!signedIn) {
        return envelope(401, "unauthorized", "sign in required");
      }
      if (!granted.includes("admin.settings")) {
        return envelope(403, "forbidden", "missing permission admin.settings");
      }
      const body = deleteWatchesRequestSchema.safeParse(await request.json());
      if (!body.success) {
        return envelope(422, "validation_failed", "invalid watch_ids");
      }
      const ids = body.data.watch_ids;
      const known = (list: readonly Watch[], id: string): boolean =>
        list.some((candidate) => candidate.id === id);
      const active = ids.filter((id) => known(mockNowPlaying, id));
      const deleted = ids.filter(
        (id) => !deletedWatches.has(id) && known(mockPlaybackHistory, id),
      );
      deleted.forEach((id) => deletedWatches.add(id));
      return HttpResponse.json({
        deleted,
        still_active: active,
        not_found: ids.filter(
          (id) => !deleted.includes(id) && !active.includes(id),
        ),
      });
    }),
  ),
  http.post(
    "*/api/v1/playback/watches/:id/stop",
    jsonApi(
      ({ params }) =>
        sessionCommandDenial(params.id) ??
        new HttpResponse(null, { status: 204 }),
    ),
  ),
  http.post(
    "*/api/v1/playback/watches/:id/message",
    jsonApi(async ({ params, request }) => {
      if (!sendsJson(request)) {
        return envelope(415, "unsupported_media_type", "expected JSON");
      }
      const body = z
        .object({ text: sessionMessageSchema })
        .safeParse(await request.json());
      if (!body.success) {
        return envelope(422, "validation_failed", "invalid message");
      }
      return (
        sessionCommandDenial(params.id) ??
        new HttpResponse(null, { status: 204 })
      );
    }),
  ),
];

export const handlers = [
  ...createDownloadHandlers({
    jsonApi,
    denial: () => permissionDenial("downloads.manage"),
  }),
  ...createDownloadClientHandlers({
    jsonApi,
    denial: () => permissionDenial("admin.settings"),
  }),
  ...createIndexerHandlers({
    jsonApi,
    denial: () => permissionDenial("admin.settings"),
    listDenial: () =>
      anyPermissionDenial(["admin.settings", "releases.search"]),
  }),
  ...createReleaseHandlers({
    jsonApi,
    denial: () => permissionDenial("releases.search"),
  }),
  ...createBackupHandlers({
    jsonApi,
    denial: () => permissionDenial("admin.backup"),
  }),
  ...createConnectionsHandlers({
    jsonApi,
    denial: () => permissionDenial("admin.settings"),
    registered: () => [
      ...downloadManagers.map(({ id, name }) => ({
        kind: "download_manager" as const,
        id,
        name,
      })),
      ...mediaServers.map(({ id, name }) => ({
        kind: "media_server" as const,
        id,
        name,
      })),
      ...mockHelperConnections(),
    ],
  }),
  ...createReportHandlers({
    jsonApi,
    denial: () => anyPermissionDenial(["requests.create", "reports.manage"]),
    handles: () => granted.includes("reports.manage"),
    username: () => mockAccount.username,
    refuse: (status, code) => envelope(status, code, "refused"),
  }),
  ...createContactHandlers({
    jsonApi,
    ownDenial: () => permissionDenial("notifications.manage.own"),
    accountsDenial: () => permissionDenial("users.manage"),
    notFound: () => envelope(404, "not_found", "link not found"),
    invalid: (field) =>
      HttpResponse.json(
        {
          code: "validation_failed",
          message: "invalid request",
          fields: [{ field, message: "is not valid" }],
        },
        { status: 422 },
      ),
  }),
  ...createPeopleHandlers({
    jsonApi,
    denial: () => permissionDenial("users.manage"),
    notFound: (message) => envelope(404, "not_found", message),
    administrator: () =>
      envelope(
        409,
        "media_user_administrator",
        "media-server administrators cannot be changed from Bloom",
      ),
    servers: () =>
      mediaServers.map((server) => ({
        id: server.id,
        name: server.name,
        manage_users: server.capabilities.manage_users,
        set_password: server.capabilities.set_password,
      })),
  }),
  ...accountHandlers,
  ...catalogHandlers,
  ...recentlyAddedHandlers,
  ...discoverHandlers,
  ...importHandlers,
  ...notificationHandlers,
  ...statsHandlers,
  ...requestHandlers,
  ...roleQuotaHandlers,
  http.get(
    "*/api/v1/playback/watches/:id",
    jsonApi(({ params }) => {
      const denied = playbackDenial();
      if (denied !== undefined) {
        return denied;
      }
      if (
        typeof params.id !== "string" ||
        !z.uuid().safeParse(params.id).success
      ) {
        return envelope(422, "validation_failed", "invalid id");
      }
      const watch = [...mockNowPlaying, ...mockPlaybackHistory].find(
        (candidate) => candidate.id === params.id,
      );
      return watch === undefined
        ? envelope(404, "not_found", "watch not found")
        : HttpResponse.json(watch);
    }),
  ),
  ...sessionControlHandlers,
  http.get(
    "*/api/v1/playback/watches/:id/positions",
    jsonApi(({ params }) => {
      const denied = playbackDenial();
      if (denied !== undefined) {
        return denied;
      }
      if (
        typeof params.id !== "string" ||
        !z.uuid().safeParse(params.id).success
      ) {
        return envelope(422, "validation_failed", "invalid id");
      }
      const items = watchPositions(params.id);
      if (items === undefined) {
        return envelope(404, "not_found", "watch not found");
      }
      return HttpResponse.json({ items });
    }),
  ),
  // The real proxy passes only JPEG, PNG, and WebP through; the preview
  // gets a drawn stand-in so tiles and cards can be looked at.
  http.get(
    "*/api/v1/media-servers/:serverId/items/:itemId/image",
    ({ params, request }) => {
      const denial = anyPermissionDenial([
        "stats.read.all",
        "stats.read.own",
        "requests.read.own",
        "requests.create",
      ]);
      if (denial !== undefined) {
        return new HttpResponse(null, { status: denial.status });
      }
      const itemId = String(params.itemId);
      const wide = new URL(request.url).searchParams.get("max_width") === "640";
      const known = [...mockNowPlaying, ...mockPlaybackHistory].find(
        (candidate) => candidate.item_id === itemId,
      );
      const recent = mockRecentlyAdded.find(
        (candidate) => candidate.item_id === itemId,
      );
      const label =
        known === undefined && recent !== undefined
          ? recent.title.slice(0, 12)
          : mockImageLabel(known, itemId);
      let hue = 0;
      for (let index = 0; index < itemId.length; index += 1) {
        hue = (hue + itemId.charCodeAt(index)) % 360;
      }
      const [w, h] = wide ? [640, 360] : [400, 600];
      const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${String(w)}" height="${String(h)}" viewBox="0 0 ${String(w)} ${String(h)}"><rect width="100%" height="100%" fill="hsl(${String(hue)} 40% 28%)"/><text x="50%" y="52%" text-anchor="middle" font-family="sans-serif" font-size="36" fill="white">${label}</text></svg>`;
      return new HttpResponse(svg, {
        status: 200,
        headers: {
          "Content-Type": "image/svg+xml",
          "Cache-Control": "private, max-age=86400",
        },
      });
    },
  ),
  http.get(
    "*/api/v1/playback/now",
    jsonApi(
      () => playbackDenial() ?? HttpResponse.json({ items: mockNowPlaying }),
    ),
  ),
  http.get(
    "*/api/v1/activity",
    jsonApi(
      ({ request }) =>
        playbackDenial() ?? playbackActivity(new URL(request.url)),
    ),
  ),
  http.get(
    "*/api/v1/media-servers/:id/users/:userId/timeline",
    jsonApi(
      ({ request, params }) =>
        playbackDenial() ??
        playbackTimeline(
          new URL(request.url),
          String(params.id),
          decodeURIComponent(String(params.userId)),
        ),
    ),
  ),
  http.get(
    "*/api/v1/media-servers/:id/exclusions",
    jsonApi(({ params }) => {
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      const serverId = String(params.id);
      if (!mediaServers.some((server) => server.id === serverId)) {
        return envelope(404, "not_found", "media server not found");
      }
      return HttpResponse.json({
        media_server_id: serverId,
        ...exclusionsFor(serverId),
      });
    }),
  ),
  http.put(
    "*/api/v1/media-servers/:id/exclusions",
    jsonApi(async ({ request, params }) => {
      const denied = mediaServerDenial();
      if (denied !== undefined) {
        return denied;
      }
      if (!sendsJson(request)) {
        return envelope(415, "unsupported_media_type", "expected JSON");
      }
      const serverId = String(params.id);
      if (!mediaServers.some((server) => server.id === serverId)) {
        return envelope(404, "not_found", "media server not found");
      }
      const body = replaceExclusionsRequestSchema.safeParse(
        await request.json(),
      );
      if (!body.success) {
        return envelope(422, "validation_failed", "invalid exclusions");
      }
      exclusionsByServer.set(serverId, body.data);
      return HttpResponse.json({ media_server_id: serverId, ...body.data });
    }),
  ),
  http.get(
    "*/api/v1/playback/history",
    jsonApi(
      ({ request }) =>
        playbackDenial() ?? playbackHistory(new URL(request.url)),
    ),
  ),
  http.get(
    "*/api/v1/invites/servers",
    jsonApi(
      ({ request }) =>
        inviteDenial() ??
        pagedItems(
          new URL(request.url),
          mediaServersQuerySchema,
          mediaServers.map((server) => ({ id: server.id, name: server.name })),
        ),
    ),
  ),
  http.get(
    "*/api/v1/invites/provisioning-failures",
    jsonApi(
      () =>
        permissionDenial("admin.settings") ??
        HttpResponse.json({ items: provisioningFailures, next_cursor: "" }),
    ),
  ),
  http.delete(
    "*/api/v1/invites/provisioning-failures/:id",
    jsonApi(({ params }) => {
      const denied = permissionDenial("admin.settings");
      if (denied !== undefined) {
        return denied;
      }
      provisioningFailures = provisioningFailures.filter(
        (failure) => failure.id !== params.id,
      );
      return new HttpResponse(null, { status: 204 });
    }),
  ),
  http.get(
    "*/api/v1/invites/servers/:id/libraries",
    jsonApi(
      () => inviteDenial() ?? HttpResponse.json({ items: mockLibraryChoices }),
    ),
  ),
  http.get(
    "*/api/v1/invites",
    jsonApi(
      ({ request }) =>
        inviteDenial() ??
        pagedItems(
          new URL(request.url),
          invitesQuerySchema,
          newestFirst(invites),
        ),
    ),
  ),
  http.post(
    "*/api/v1/invites",
    jsonApi(
      async ({ request }) => inviteDenial() ?? (await createInvite(request)),
    ),
  ),
  http.get(
    "*/api/v1/invites/:id",
    jsonApi(({ params }) => {
      const denied = inviteDenial();
      if (denied !== undefined) {
        return denied;
      }
      const found = inviteById(params.id);
      return found.response ?? HttpResponse.json(found.invite);
    }),
  ),
  http.delete(
    "*/api/v1/invites/:id",
    jsonApi(({ params }) => inviteDenial() ?? revokeInvite(params.id)),
  ),
  http.get(
    "*/api/v1/invite/:code",
    jsonApi(({ params }) => previewInvite(params.code)),
  ),
  http.post(
    "*/api/v1/invite/:code/accept",
    jsonApi(({ params, request }) => acceptInvite(params.code, request)),
  ),
  http.get(
    "*/api/v1/media-servers",
    jsonApi(
      ({ request }) =>
        mediaServerDenial() ??
        pagedItems(new URL(request.url), mediaServersQuerySchema, mediaServers),
    ),
  ),
  http.post(
    "*/api/v1/media-servers",
    jsonApi(
      async ({ request }) =>
        mediaServerDenial() ?? (await registerMediaServer(request)),
    ),
  ),
  http.put(
    "*/api/v1/media-servers/:id/public-url",
    jsonApi(
      async ({ params, request }) =>
        mediaServerDenial() ?? (await setPublicUrl(params.id, request)),
    ),
  ),
  http.delete(
    "*/api/v1/media-servers/:id",
    jsonApi(
      ({ params }) => mediaServerDenial() ?? removeMediaServer(params.id),
    ),
  ),
  http.get(
    "*/api/v1/roles",
    jsonApi(({ request }) => {
      if (!signedIn) {
        return envelope(401, "unauthorized", "sign in required");
      }
      if (!granted.includes("admin.roles")) {
        return envelope(403, "forbidden", "missing permission admin.roles");
      }
      return rolesPage(new URL(request.url));
    }),
  ),
  http.get(
    "*/api/v1/version",
    jsonApi(() => HttpResponse.json(mockVersion)),
  ),
  http.get(
    "*/api/v1/auth/providers",
    jsonApi(() =>
      HttpResponse.json({
        providers: [...providers, ...mediaSignInProviders(mediaServers)],
      }),
    ),
  ),
  http.get(
    "*/api/v1/auth/me",
    jsonApi(() =>
      signedIn
        ? HttpResponse.json(currentSession())
        : envelope(401, "unauthorized", "sign in required"),
    ),
  ),
  http.post(
    "*/api/v1/auth/login",
    jsonApi(async ({ request }) => {
      if (!sendsJson(request)) {
        return envelope(415, "unsupported_media_type", "expected JSON");
      }
      const input = loginRequestSchema.safeParse(await request.json());
      if (!input.success) {
        return envelope(422, "validation_failed", "invalid input");
      }
      if (input.data.username === RATE_LIMITED_USERNAME) {
        return envelope(429, "rate_limited", "too many attempts", {
          "retry-after": String(RATE_LIMIT_RETRY_AFTER_SECONDS),
        });
      }
      if (
        input.data.username !== mockCredentials.username ||
        input.data.password !== mockCredentials.password
      ) {
        return envelope(401, "invalid_credentials", "invalid credentials");
      }
      signedIn = true;
      return HttpResponse.json(currentSession());
    }),
  ),
  ...authority.roleHandlers(),
  ...authority.accountHandlers(),
  ...authority.ownHandlers(),
  ...authority.apiKeyHandlers(),
  ...signupHelpHandlers({
    envelope,
    denial: () => mediaServerDenial(),
    signedIn: () => signedIn,
    servers: () => mediaServers,
  }),
  ...signInHandlers({
    envelope,
    denial: () => mediaServerDenial(),
    servers: () => mediaServers,
    roles: () => authority.roles(),
    signIn: () => {
      signedIn = true;
      return currentSession();
    },
  }),
  http.post(
    "*/api/v1/auth/logout",
    jsonApi(async ({ request }) => {
      if ((await request.text()).length !== 0) {
        return envelope(400, "invalid_argument", "unexpected body");
      }
      if (!signedIn) {
        return envelope(401, "unauthorized", "sign in required");
      }
      signedIn = false;
      return new HttpResponse(null, { status: 204 });
    }),
  ),
];
