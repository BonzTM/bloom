import { http, HttpResponse } from "msw";
import {
  loginRequestSchema,
  type MediaServerProvider,
  type Session,
} from "../features/auth/api/auth-schemas.js";
import {
  mediaServerSignInInputSchema,
  type MediaServerSignIn,
} from "../features/media-servers/api/sign-in-schemas.js";
import type { Role } from "../features/roles/api/roles-schemas.js";
import type { ErrorCode } from "./handlers.js";

type Settings = Readonly<{
  enabled: boolean;
  default_role_id: string;
  match_usernames?: boolean;
}>;

// What the sign-in mock needs from the process-wide mock session.
export type SignInMockContext = Readonly<{
  envelope: (status: number, code: ErrorCode, message: string) => Response;
  denial: () => Response | undefined;
  servers: () => readonly { id: string; name: string }[];
  roles: () => readonly Role[];
  signIn: () => Session;
}>;

// Media users the mock servers know. Each stands for one outcome.
export const mockMediaPassword = "media password";
export const mockMediaUsers = {
  linked: "mia",
  conflict: "admin",
  serverDown: "offline",
} as const;

let settings = new Map<string, Settings>();

export function resetMockSignIn(): void {
  settings = new Map();
}

export function setMockMediaSignIn(serverId: string, next: Settings): void {
  settings.set(serverId, next);
}

export function mediaSignInProviders(
  servers: readonly { id: string; name: string }[],
): MediaServerProvider[] {
  return servers
    .filter((server) => settings.get(server.id)?.enabled === true)
    .map((server) => ({
      id: "media_server",
      display_name: server.name,
      media_server_id: server.id,
    }));
}

// The server through which a new media user can sign in to Bloom, if any.
export function mediaSignInForNewUsers(
  serverId: string,
): { sign_in_media_server_id: string } | undefined {
  const stored = settings.get(serverId);
  return stored?.enabled === true && stored.default_role_id !== ""
    ? { sign_in_media_server_id: serverId }
    : undefined;
}

function currentSettings(
  context: SignInMockContext,
  serverId: string,
): MediaServerSignIn {
  const stored = settings.get(serverId) ?? {
    enabled: false,
    default_role_id: "",
  };
  const roles = context.roles();
  return {
    match_usernames: true,
    ...stored,
    default_role:
      roles.find((role) => role.id === stored.default_role_id)?.name ?? "",
    available_roles: roles.map((role) => ({
      id: role.id,
      name: role.name,
      administrative: role.permissions.some(
        (name) => name.startsWith("admin.") || name === "users.manage",
      ),
    })),
  };
}

export function signInHandlers(context: SignInMockContext) {
  const { envelope } = context;
  return [
    http.get("*/api/v1/media-servers/:id/sign-in", ({ params }) => {
      const id = String(params.id);
      return (
        context.denial() ??
        (context.servers().some((server) => server.id === id)
          ? HttpResponse.json(currentSettings(context, id))
          : envelope(404, "not_found", "no such server"))
      );
    }),
    http.put(
      "*/api/v1/media-servers/:id/sign-in",
      async ({ params, request }) => {
        const id = String(params.id);
        const denied = context.denial();
        if (denied !== undefined) {
          return denied;
        }
        const input = mediaServerSignInInputSchema.safeParse(
          await request.json(),
        );
        if (!input.success) {
          return envelope(422, "validation_failed", "invalid settings");
        }
        settings.set(id, input.data);
        return HttpResponse.json(currentSettings(context, id));
      },
    ),
    http.post(
      "*/api/v1/auth/media-servers/:id/login",
      async ({ params, request }) => {
        if (settings.get(String(params.id))?.enabled !== true) {
          return envelope(404, "not_found", "sign-in is off");
        }
        const input = loginRequestSchema.safeParse(await request.json());
        if (!input.success) {
          return envelope(422, "validation_failed", "invalid input");
        }
        const { username, password } = input.data;
        if (username === mockMediaUsers.serverDown) {
          return envelope(502, "media_server_failure", "Bad Gateway");
        }
        if (password !== mockMediaPassword) {
          return envelope(401, "invalid_credentials", "invalid credentials");
        }
        if (username === mockMediaUsers.conflict) {
          return envelope(409, "account_conflict", "username in use");
        }
        if (username !== mockMediaUsers.linked) {
          return envelope(403, "provisioning_disabled", "no account");
        }
        return HttpResponse.json(context.signIn());
      },
    ),
  ];
}
