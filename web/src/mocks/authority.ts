import { http, HttpResponse } from "msw";
import { z } from "zod/v4";
import {
  apiKeyLifetimeSchema,
  createAccountInputSchema,
  type AdminAccount,
  type ApiKey,
  type OwnSession,
} from "../features/accounts/api/accounts-schemas.js";
import {
  loginRequestSchema,
  type KnownPermission,
} from "../features/auth/api/auth-schemas.js";
import {
  requestQuotaInputSchema,
  type RequestQuota,
} from "../features/roles/api/quota-schemas.js";
import {
  roleInputSchema,
  type Role,
} from "../features/roles/api/roles-schemas.js";
import type { ErrorCode } from "./handlers.js";
import { mockMediaPassword } from "./sign-in.js";

type StoredAccount = Omit<AdminAccount, "is_self">;

// What the account and role mock needs from the process-wide mock state.
export type AuthorityMockContext = Readonly<{
  envelope: (status: number, code: ErrorCode, message: string) => Response;
  denial: (permission: KnownPermission) => Response | undefined;
  granted: () => readonly KnownPermission[];
  selfId: string;
  servers: () => readonly { id: string; name: string }[];
  initialAccounts: readonly StoredAccount[];
  initialRoles: readonly Role[];
}>;

const DESCRIPTIONS: Readonly<Record<KnownPermission, string>> = {
  "users.read": "See who has an account.",
  "users.invite": "Create and revoke invites.",
  "users.manage": "Create, disable and delete accounts.",
  "requests.read.own": "See their own requests.",
  "requests.create": "Browse titles and request them.",
  "requests.approve": "See everyone's requests and approve or decline them.",
  "requests.auto_approve":
    "Get their own requests approved at once. Their quota still applies.",
  "reports.manage":
    "See everyone's problem reports, answer them, and resolve them.",
  "stats.read.own": "See their own watch statistics.",
  "stats.read.all": "See everyone's playback, history and statistics.",
  "admin.settings":
    "Change servers, download managers, notifications and other settings.",
  "admin.roles": "Create roles and decide who holds them.",
  "admin.backup":
    "Download a backup of everything. It has names, email addresses, watch history, and password hashes.",
  "releases.search":
    "Search the indexers for releases. Each search counts for the limits of the sites.",
  "downloads.manage":
    "See every download that Bloom sent, and give one up. With releases.search, send releases to the download clients.",
  "notifications.manage.own":
    "Choose their own notifications and follow titles.",
  "account.manage.own":
    "Manage their own account: password, sessions, and linked media users.",
  "api_keys.manage.own":
    "Create and revoke API keys that act as their own account.",
};

function incorrectPassword(): Response {
  return HttpResponse.json(
    {
      code: "validation_failed",
      message: "request validation failed",
      fields: [
        {
          field: "current_password",
          code: "incorrect",
          message: "the current password is incorrect",
        },
      ],
      request_id: "req-mock",
    },
    { status: 422 },
  );
}

export const mockCurrentPassword = "correct horse";

const initialSessions: readonly OwnSession[] = [
  {
    id: "a".repeat(32),
    user_agent:
      "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0",
    started_at: "2026-09-28T09:00:00Z",
    expires_at: "2026-10-28T09:00:00Z",
    current: true,
  },
  {
    id: "b".repeat(32),
    user_agent:
      "Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0 Mobile Safari/537.36",
    started_at: "2026-09-20T19:30:00Z",
    expires_at: "2026-10-20T19:30:00Z",
    current: false,
  },
];

// What the mock server answers once for a new key.
export const mockApiKey = `bloom_${"k".repeat(43)}`;

const ALICE_KEY: ApiKey = {
  id: "7c1d2e3f-0000-4000-8000-000000000001",
  name: "Nightly report",
  created_at: "2026-11-01T08:00:00Z",
  expires_at: "2027-11-01T08:00:00Z",
  expired: false,
};

function initialApiKeys(): Map<string, readonly ApiKey[]> {
  return new Map([["alice", [ALICE_KEY]]]);
}

// The mutable accounts, roles, quotas, and sessions of the mock server.
export class AuthorityMock {
  readonly #context: AuthorityMockContext;
  #accounts: readonly StoredAccount[];
  #roles: readonly Role[];
  #sessions: readonly OwnSession[] = initialSessions;
  #apiKeys = initialApiKeys();
  #quotas = new Map<string, RequestQuota>();

  constructor(context: AuthorityMockContext) {
    this.#context = context;
    this.#accounts = context.initialAccounts;
    this.#roles = context.initialRoles;
  }

  reset(): void {
    this.#accounts = this.#context.initialAccounts;
    this.#roles = this.#context.initialRoles;
    this.#sessions = initialSessions;
    this.#apiKeys = initialApiKeys();
    this.#quotas = new Map();
  }

  roles(): readonly Role[] {
    return this.#roles;
  }

  accounts(): readonly StoredAccount[] {
    return this.#accounts;
  }

  #json(account: StoredAccount, status = 200) {
    return HttpResponse.json(
      { ...account, is_self: account.id === this.#context.selfId },
      { status },
    );
  }

  #change(id: string, next: (account: StoredAccount) => StoredAccount) {
    this.#accounts = this.#accounts.map((account) =>
      account.id === id ? next(account) : account,
    );
  }

  // Runs the handler for an account that exists and that the caller may manage.
  #withAccount(
    id: unknown,
    permission: KnownPermission,
    handler: (account: StoredAccount) => Response | Promise<Response>,
  ): Response | Promise<Response> {
    const denied = this.#context.denial(permission);
    if (denied !== undefined) {
      return denied;
    }
    const account = this.#accounts.find((item) => item.id === id);
    return account === undefined
      ? this.#context.envelope(404, "not_found", "no such account")
      : handler(account);
  }

  #saveRole(id: string | undefined, body: unknown): Response {
    const { envelope } = this.#context;
    const input = roleInputSchema.safeParse(body);
    if (!input.success) {
      return envelope(422, "validation_failed", "invalid role");
    }
    const existing = this.#roles.find((role) => role.id === id);
    if (id !== undefined && existing === undefined) {
      return envelope(404, "not_found", "no such role");
    }
    if (existing?.built_in === true) {
      return envelope(409, "role_built_in", "built-in");
    }
    const name = input.data.name.toLowerCase();
    if (
      this.#roles.some(
        (role) => role.id !== id && role.name.toLowerCase() === name,
      )
    ) {
      return envelope(409, "already_exists", "name in use");
    }
    const held: readonly string[] = this.#context.granted();
    if (input.data.permissions.some((item) => !held.includes(item))) {
      return envelope(403, "permission_not_held", "not held");
    }
    const role: Role = {
      ...input.data,
      id: existing?.id ?? "8e1c2f7a-0000-4000-8000-0000000002ff",
      built_in: false,
      created_at: existing?.created_at ?? "2026-09-28T10:00:00Z",
    };
    this.#roles = [...this.#roles.filter((item) => item.id !== id), role].sort(
      (a, b) => a.name.localeCompare(b.name),
    );
    return HttpResponse.json(role, { status: id === undefined ? 201 : 200 });
  }

  roleHandlers() {
    const { envelope, denial } = this.#context;
    return [
      http.get("*/api/v1/auth/permissions", () =>
        HttpResponse.json({
          permissions: Object.entries(DESCRIPTIONS).map(
            ([id, description]) => ({
              id,
              module: id.split(".")[0],
              description,
            }),
          ),
        }),
      ),
      http.post(
        "*/api/v1/roles",
        async ({ request }) =>
          denial("admin.roles") ??
          this.#saveRole(undefined, await request.json()),
      ),
      http.put(
        "*/api/v1/roles/:id",
        async ({ request, params }) =>
          denial("admin.roles") ??
          this.#saveRole(String(params.id), await request.json()),
      ),
      http.delete("*/api/v1/roles/:id", ({ params }) => {
        const denied = denial("admin.roles");
        if (denied !== undefined) {
          return denied;
        }
        const role = this.#roles.find((item) => item.id === params.id);
        if (role === undefined) {
          return envelope(404, "not_found", "no such role");
        }
        if (role.built_in) {
          return envelope(409, "role_built_in", "built-in");
        }
        this.#roles = this.#roles.filter((item) => item !== role);
        this.#accounts = this.#accounts.map((account) => ({
          ...account,
          roles: account.roles.filter((item) => item.id !== role.id),
        }));
        return new HttpResponse(null, { status: 204 });
      }),
    ];
  }

  accountHandlers() {
    const { envelope, denial, selfId } = this.#context;
    return [
      http.post("*/api/v1/accounts", async ({ request }) => {
        const denied = denial("users.manage");
        if (denied !== undefined) {
          return denied;
        }
        const input = createAccountInputSchema.safeParse(await request.json());
        if (!input.success) {
          return envelope(422, "validation_failed", "invalid account");
        }
        const username = input.data.username.toLowerCase();
        if (this.#accounts.some((item) => item.username === username)) {
          return envelope(409, "already_exists", "username in use");
        }
        const account: StoredAccount = {
          id: "7a000000-0000-4000-8000-0000000002ff",
          username,
          created_at: "2026-09-28T10:00:00Z",
          disabled: false,
          sign_in_method: "local",
          sign_in_methods: ["local"],
          roles: this.#roles
            .filter((role) => input.data.role_ids.includes(role.id))
            .map((role) => ({
              id: role.id,
              name: role.name,
              source: "manual",
            })),
          media_users: [],
        };
        this.#accounts = [...this.#accounts, account];
        return this.#json(account, 201);
      }),
      http.patch("*/api/v1/accounts/:id", async ({ request, params }) => {
        const body: unknown = await request.json();
        return this.#withAccount(params.id, "users.manage", (account) => {
          const input = z.object({ disabled: z.boolean() }).safeParse(body);
          if (!input.success) {
            return envelope(422, "validation_failed", "invalid change");
          }
          if (account.id === selfId) {
            return envelope(409, "own_account", "own account");
          }
          const next = { ...account, disabled: input.data.disabled };
          this.#change(account.id, () => next);
          return this.#json(next);
        });
      }),
      http.delete("*/api/v1/accounts/:id", ({ params }) =>
        this.#withAccount(params.id, "users.manage", (account) => {
          if (account.username === "alice") {
            return envelope(409, "account_has_history", "has requests");
          }
          this.#accounts = this.#accounts.filter((item) => item !== account);
          return new HttpResponse(null, { status: 204 });
        }),
      ),
      http.put("*/api/v1/accounts/:id/roles/:roleId", ({ params }) =>
        this.#withAccount(params.id, "admin.roles", (account) => {
          const role = this.#roles.find((item) => item.id === params.roleId);
          if (role === undefined) {
            return envelope(404, "not_found", "no such role");
          }
          this.#change(account.id, (item) => ({
            ...item,
            roles: [
              ...item.roles,
              { id: role.id, name: role.name, source: "manual" },
            ],
          }));
          return new HttpResponse(null, { status: 204 });
        }),
      ),
      http.delete("*/api/v1/accounts/:id/roles/:roleId", ({ params }) =>
        this.#withAccount(params.id, "admin.roles", (account) => {
          const held = account.roles.filter(
            (item) => item.id === params.roleId,
          );
          if (account.id === selfId) {
            return envelope(409, "last_role_administrator", "last one");
          }
          if (held.length > 0 && held.every((item) => item.source === "oidc")) {
            return envelope(409, "role_managed_externally", "from claims");
          }
          this.#change(account.id, (item) => ({
            ...item,
            roles: item.roles.filter(
              (role) => role.id !== params.roleId || role.source === "oidc",
            ),
          }));
          return new HttpResponse(null, { status: 204 });
        }),
      ),
      http.delete("*/api/v1/accounts/:id/media-users/:serverId", ({ params }) =>
        this.#withAccount(params.id, "admin.settings", (account) => {
          this.#change(account.id, (item) => ({
            ...item,
            media_users: item.media_users.map((link) =>
              link.media_server_id === params.serverId
                ? {
                    ...link,
                    suppressed: true,
                    active: false,
                    sign_in_authorized: false,
                  }
                : link,
            ),
          }));
          return new HttpResponse(null, { status: 204 });
        }),
      ),
      ...this.#quotaHandlers(),
    ];
  }

  // Links a media user that the media-server mock already checked.
  link(
    accountId: string,
    serverId: string,
    id: string,
    username: string,
  ): void {
    const server = this.#context.servers().find((item) => item.id === serverId);
    this.#change(accountId, (account) => ({
      ...account,
      media_users: [
        ...account.media_users.filter(
          (item) => item.media_server_id !== serverId,
        ),
        {
          media_server_id: serverId,
          media_server_name: server?.name ?? "Server",
          media_user_id: id,
          username,
          suppressed: false,
          source: "admin",
          active: true,
          sign_in_authorized: true,
        },
      ],
    }));
  }

  #quotaHandlers() {
    const path = "*/api/v1/accounts/:id/request-quota";
    const { envelope } = this.#context;
    return [
      http.get(path, ({ params }) =>
        this.#withAccount(params.id, "admin.settings", (account) => {
          const quota = this.#quotas.get(account.id);
          return quota === undefined
            ? envelope(404, "not_found", "no quota")
            : HttpResponse.json(quota);
        }),
      ),
      http.put(path, async ({ params, request }) => {
        const body: unknown = await request.json();
        return this.#withAccount(params.id, "admin.settings", (account) => {
          const input = requestQuotaInputSchema.safeParse(body);
          if (!input.success) {
            return envelope(422, "validation_failed", "invalid quota");
          }
          const quota = { scope_id: account.id, ...input.data };
          this.#quotas.set(account.id, quota);
          return HttpResponse.json(quota);
        });
      }),
      http.delete(path, ({ params }) =>
        this.#withAccount(params.id, "admin.settings", (account) => {
          this.#quotas.delete(account.id);
          return new HttpResponse(null, { status: 204 });
        }),
      ),
    ];
  }

  // Keys by username. The paths without an account are those of the signed-in person.
  apiKeyHandlers() {
    const { envelope, denial, selfId } = this.#context;
    const ownDenial = () => denial("api_keys.manage.own");
    const nameOf = (id: string): string =>
      this.#accounts.find((item) => item.id === id)?.username ?? "";
    const list = (username: string) =>
      HttpResponse.json({ items: this.#apiKeys.get(username) ?? [] });
    const revoke = (username: string, id: unknown) => {
      const keys = this.#apiKeys.get(username) ?? [];
      if (!keys.some((key) => key.id === id)) {
        return envelope(404, "not_found", "not found");
      }
      this.#apiKeys.set(
        username,
        keys.filter((key) => key.id !== id),
      );
      return new HttpResponse(null, { status: 204 });
    };
    return [
      http.get(
        "*/api/v1/me/api-keys",
        () => ownDenial() ?? list(nameOf(selfId)),
      ),
      http.post("*/api/v1/me/api-keys", async ({ request }) => {
        const denied = ownDenial();
        if (denied !== undefined) {
          return denied;
        }
        const input = z
          .strictObject({
            name: z.string().min(1).max(100),
            lifetime: apiKeyLifetimeSchema,
          })
          .parse(await request.json());
        const keys = this.#apiKeys.get(nameOf(selfId)) ?? [];
        if (input.name === "One too many") {
          return envelope(409, "api_key_limit", "too many API keys");
        }
        const key: ApiKey = {
          id: crypto.randomUUID(),
          name: input.name,
          created_at: "2026-12-01T12:00:00Z",
          expires_at:
            input.lifetime === "never" ? null : "2027-12-01T12:00:00Z",
          expired: false,
        };
        this.#apiKeys.set(nameOf(selfId), [key, ...keys]);
        return HttpResponse.json(
          { key: mockApiKey, api_key: key },
          { status: 201 },
        );
      }),
      http.delete(
        "*/api/v1/me/api-keys/:id",
        ({ params }) => ownDenial() ?? revoke(nameOf(selfId), params.id),
      ),
      http.get("*/api/v1/accounts/:id/api-keys", ({ params }) =>
        this.#withAccount(params.id, "users.manage", (account) =>
          account.username === "member-07"
            ? envelope(403, "permission_not_held", "more permissions")
            : list(account.username),
        ),
      ),
      http.delete("*/api/v1/accounts/:id/api-keys/:keyId", ({ params }) =>
        this.#withAccount(params.id, "users.manage", (account) =>
          revoke(account.username, params.keyId),
        ),
      ),
    ];
  }

  ownHandlers() {
    const { envelope, denial, selfId } = this.#context;
    const ownDenial = () => denial("account.manage.own");
    const own = (): StoredAccount => {
      const account = this.#accounts.find((item) => item.id === selfId);
      if (account === undefined) {
        throw new Error("mock server: the signed-in account is missing");
      }
      return account;
    };
    return [
      http.get("*/api/v1/me/account", () => ownDenial() ?? this.#json(own())),
      http.put("*/api/v1/me/password", async ({ request }) => {
        const denied = ownDenial();
        if (denied !== undefined) {
          return denied;
        }
        const input = z
          .strictObject({
            current_password: z.string().min(1),
            new_password: z.string().min(1),
            unlink_media_server_ids: z.array(z.uuid()),
          })
          .safeParse(await request.json());
        if (
          !input.success ||
          input.data.current_password !== mockCurrentPassword
        ) {
          return incorrectPassword();
        }
        const unlinked = input.data.unlink_media_server_ids;
        this.#change(selfId, (account) => ({
          ...account,
          media_users: account.media_users.filter(
            (link) => !unlinked.includes(link.media_server_id),
          ),
        }));
        this.#sessions = this.#sessions.filter((item) => item.current);
        return new HttpResponse(null, { status: 204 });
      }),
      http.delete("*/api/v1/me/media-users/:serverId", ({ params }) => {
        const denied = ownDenial();
        if (denied !== undefined) {
          return denied;
        }
        this.#change(selfId, (account) => ({
          ...account,
          media_users: account.media_users.filter(
            (link) => link.media_server_id !== params.serverId,
          ),
        }));
        return new HttpResponse(null, { status: 204 });
      }),
      http.get(
        "*/api/v1/me/sessions",
        () => ownDenial() ?? HttpResponse.json({ items: this.#sessions }),
      ),
      http.delete("*/api/v1/me/sessions", () => {
        const denied = ownDenial();
        if (denied !== undefined) {
          return denied;
        }
        this.#sessions = this.#sessions.filter((item) => item.current);
        return new HttpResponse(null, { status: 204 });
      }),
      http.delete("*/api/v1/me/sessions/:id", ({ params }) => {
        const denied = ownDenial();
        if (denied !== undefined) {
          return denied;
        }
        this.#sessions = this.#sessions.filter((item) => item.id !== params.id);
        return new HttpResponse(null, { status: 204 });
      }),
      http.put(
        "*/api/v1/me/media-users/:serverId",
        async ({ params, request }) => {
          const denied = ownDenial();
          if (denied !== undefined) {
            return denied;
          }
          const input = loginRequestSchema
            .extend({ current_password: z.string() })
            .safeParse(await request.json());
          if (input.data?.current_password !== mockCurrentPassword) {
            return incorrectPassword();
          }
          if (!input.success || input.data.password !== mockMediaPassword) {
            return envelope(401, "invalid_credentials", "invalid credentials");
          }
          this.link(
            selfId,
            String(params.serverId),
            "jf-own",
            input.data.username,
          );
          return this.#json(own());
        },
      ),
    ];
  }
}
