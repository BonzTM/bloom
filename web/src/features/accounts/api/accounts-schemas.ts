import { z } from "zod";

// Bounds from the contract: a page is at most 100 accounts, a cursor at most
// 2048 characters, and a search at most 128 bytes with no control characters.
export const ACCOUNT_PAGE = 50;
export const MAX_ACCOUNT_CURSOR_LENGTH = 2048;
export const MAX_ACCOUNT_SEARCH_BYTES = 128;

const CONTROL_CHARACTERS = /\p{Cc}/u;

export const accountSearchSchema = z
  .string()
  .refine((value) => !CONTROL_CHARACTERS.test(value), {
    error: "A search cannot contain control characters.",
  })
  .refine(
    (value) =>
      new TextEncoder().encode(value).byteLength <= MAX_ACCOUNT_SEARCH_BYTES,
    { error: "A search is at most 128 bytes." },
  );

export const accountCursorSchema = z
  .string()
  .min(1)
  .max(MAX_ACCOUNT_CURSOR_LENGTH);

export const signInMethodSchema = z.enum([
  "local",
  "oidc",
  "both",
  "media_server",
  "none",
]);

export type SignInMethod = z.output<typeof signInMethodSchema>;

export const accountRoleAssignmentSchema = z.object({
  id: z.uuid(),
  name: z.string().min(1),
  source: z.enum(["manual", "oidc"]),
});

export type AccountRoleAssignment = z.output<
  typeof accountRoleAssignmentSchema
>;

export const accountLinkedMediaUserSchema = z.object({
  media_server_id: z.uuid(),
  media_server_name: z.string().min(1),
  media_user_id: z.string().min(1),
  username: z.string().min(1),
  suppressed: z.boolean(),
  source: z.enum(["invite", "match", "admin"]),
  // Whether the account sees the media user's data, and whether the media user
  // may sign in as the account.
  active: z.boolean(),
  sign_in_authorized: z.boolean(),
});

export type AccountLinkedMediaUser = z.output<
  typeof accountLinkedMediaUserSchema
>;

export const adminAccountSchema = z.object({
  id: z.uuid(),
  username: z.string().min(1),
  created_at: z.string().min(1),
  disabled: z.boolean(),
  sign_in_method: signInMethodSchema,
  sign_in_methods: z.array(z.enum(["local", "oidc", "media_server"])),
  roles: z.array(accountRoleAssignmentSchema).max(100),
  media_users: z.array(accountLinkedMediaUserSchema).max(100),
  is_self: z.boolean(),
});

export type AdminAccount = z.output<typeof adminAccountSchema>;

export const adminAccountsResponseSchema = z.object({
  items: z.array(adminAccountSchema).max(100),
  next_cursor: z.string().max(MAX_ACCOUNT_CURSOR_LENGTH),
});

export type AdminAccountsPage = z.output<typeof adminAccountsResponseSchema>;

export const accountIdSchema = z.uuid();

export const createAccountInputSchema = z.object({
  username: z.string().trim().min(3, "Use at least 3 characters.").max(64),
  password: z.string().min(1, "Enter a password.").max(1024),
  role_ids: z.array(z.uuid()).max(25),
});

export type CreateAccountInput = z.output<typeof createAccountInputSchema>;

export const ownSessionsSchema = z.object({
  items: z
    .array(
      z.object({
        id: z.string().min(1),
        user_agent: z.string(),
        started_at: z.string().optional(),
        expires_at: z.string(),
        current: z.boolean(),
      }),
    )
    .max(100),
});

export type OwnSession = z.output<typeof ownSessionsSchema>["items"][number];

// How long a new key works, in the words of the page.
export const API_KEY_LIFETIMES = {
  "30d": "After 30 days",
  "90d": "After 90 days",
  "1y": "After a year",
  never: "Never",
} as const;

export const apiKeyLifetimeSchema = z.enum(["30d", "90d", "1y", "never"]);

export type ApiKeyLifetime = z.output<typeof apiKeyLifetimeSchema>;

export const apiKeySchema = z.object({
  id: z.uuid(),
  name: z.string().min(1),
  created_at: z.string(),
  expires_at: z.string().nullable(),
  expired: z.boolean(),
});

export type ApiKey = z.output<typeof apiKeySchema>;

export const apiKeysSchema = z.object({ items: z.array(apiKeySchema).max(25) });

export const createdApiKeySchema = z.object({
  key: z.string().min(1),
  api_key: apiKeySchema,
});

export type CreatedApiKey = z.output<typeof createdApiKeySchema>;

export type ChangePasswordInput = Readonly<{
  current_password: string;
  new_password: string;
  unlink_media_server_ids: readonly string[];
}>;

export type OwnLinkInput = Readonly<{
  username: string;
  password: string;
  // The Bloom password, for an account that has one.
  current_password?: string;
}>;
