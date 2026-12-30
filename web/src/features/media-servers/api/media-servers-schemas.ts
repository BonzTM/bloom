import { z } from "zod/v4";

// Wire contract for `/api/v1/media-servers`, mirroring `MediaServer`,
// `MediaServersResponse`, `CreateMediaServerRequest`, and
// `CreateMediaServerResponse` in api/openapi.yaml. Unknown response fields
// are stripped so the backend can extend payloads without breaking the UI.
const MAX_PAGE_ITEMS = 100;
const MAX_CURSOR_LENGTH = 400;
const MAX_NAME_BYTES = 100;
const MAX_URL_BYTES = 2048;
const MAX_API_KEY_BYTES = 4096;

export const mediaServerKindSchema = z.enum(["jellyfin"]);

export type MediaServerKind = z.output<typeof mediaServerKindSchema>;

export const capabilitiesSchema = z.object({
  create_user_with_password: z.boolean(),
  set_password: z.boolean(),
  quick_connect_approval: z.boolean(),
  provider_id_lookup: z.boolean(),
  control_sessions: z.boolean(),
  manage_users: z.boolean(),
});

export type Capabilities = z.output<typeof capabilitiesSchema>;

export const mediaServerSchema = z.object({
  id: z.uuid(),
  kind: mediaServerKindSchema,
  name: z
    .string()
    .min(1)
    .refine((value) => utf8Length(value) <= MAX_NAME_BYTES),
  base_url: z
    .url({ protocol: /^https?$/u })
    .refine((value) => utf8Length(value) <= MAX_URL_BYTES),
  allow_insecure: z.boolean(),
  // The address people open in a browser, or empty.
  public_url: z.string().refine((value) => utf8Length(value) <= MAX_URL_BYTES),
  created_at: z.iso.datetime({ offset: true }),
  updated_at: z.iso.datetime({ offset: true }),
  capabilities: capabilitiesSchema,
});

export type MediaServer = z.output<typeof mediaServerSchema>;

// The optional public address as the server accepts it: empty, or an http(s)
// address without credentials, query, or fragment.
export const publicUrlSchema = z
  .string()
  .trim()
  .refine(
    (value) => value === "" || isPlainWebAddress(value),
    "Enter an http:// or https:// address without a query, or leave it empty.",
  )
  .refine(
    (value) => utf8Length(value) <= MAX_URL_BYTES,
    `Use an address of at most ${String(MAX_URL_BYTES)} bytes.`,
  );

function isPlainWebAddress(value: string): boolean {
  if (!URL.canParse(value) || /[?#]/u.test(value)) {
    return false;
  }
  const url = new URL(value);
  return (
    (url.protocol === "http:" || url.protocol === "https:") &&
    url.username === "" &&
    url.password === ""
  );
}

export const serverInfoSchema = z.object({
  name: z.string().min(1),
  version: z.string().min(1),
  id: z.string().min(1),
});

export type ServerInfo = z.output<typeof serverInfoSchema>;

// An empty `next_cursor` marks the final page.
export const mediaServersPageSchema = z.object({
  items: z.array(mediaServerSchema).max(MAX_PAGE_ITEMS),
  next_cursor: z.string().max(MAX_CURSOR_LENGTH),
});

export type MediaServersPage = z.output<typeof mediaServersPageSchema>;

export const mediaServersCursorSchema = z
  .string()
  .min(1)
  .max(MAX_CURSOR_LENGTH);

export const registeredMediaServerSchema = z.object({
  server: mediaServerSchema,
  info: serverInfoSchema,
});

export type RegisteredMediaServer = z.output<
  typeof registeredMediaServerSchema
>;

// The bounds the server enforces, checked here so a person hears about a
// problem before the request leaves the browser. Sizes are UTF-8 bytes, as
// the contract measures them.
export const registerMediaServerInputSchema = z.object({
  kind: mediaServerKindSchema,
  name: z
    .string()
    .trim()
    .min(1, "Enter a name for this server.")
    .refine(
      (value) => utf8Length(value) <= MAX_NAME_BYTES,
      `Use a name of at most ${String(MAX_NAME_BYTES)} bytes.`,
    ),
  base_url: z
    .string()
    .trim()
    .min(1, "Enter the server address.")
    .regex(/^https?:\/\/\S+$/u, "Enter an http:// or https:// address.")
    .refine(
      (value) => utf8Length(value) <= MAX_URL_BYTES,
      `Use an address of at most ${String(MAX_URL_BYTES)} bytes.`,
    ),
  api_key: z
    .string()
    .min(1, "Enter the API key.")
    .refine(
      (value) => utf8Length(value) <= MAX_API_KEY_BYTES,
      `Use an API key of at most ${String(MAX_API_KEY_BYTES)} bytes.`,
    )
    .refine(
      (value) => !/[\p{Cc}]/u.test(value),
      "The API key must not contain control characters.",
    ),
  allow_insecure: z.boolean().default(false),
});

export type RegisterMediaServerInput = z.output<
  typeof registerMediaServerInputSchema
>;

// The exact request the server accepts: `CreateMediaServerRequest` is closed
// (unknown fields are rejected), the address is a complete http(s) URL, and
// the name is already trimmed. The API slice parses every request through
// it, and the mock server accepts nothing looser.
export const registerMediaServerRequestSchema = z.strictObject({
  kind: mediaServerKindSchema,
  name: z
    .string()
    .min(1)
    .refine((value) => value === value.trim())
    .refine((value) => utf8Length(value) <= MAX_NAME_BYTES),
  base_url: z
    .url({ protocol: /^https?$/u })
    .refine((value) => utf8Length(value) <= MAX_URL_BYTES),
  api_key: z
    .string()
    .min(1)
    .refine((value) => utf8Length(value) <= MAX_API_KEY_BYTES)
    .refine((value) => !/[\p{Cc}]/u.test(value)),
  allow_insecure: z.boolean().default(false),
});

export type RegisterMediaServerRequest = z.output<
  typeof registerMediaServerRequestSchema
>;

export const mediaServerIdSchema = z.uuid();

function utf8Length(value: string): number {
  return new TextEncoder().encode(value).length;
}

// ---- collection exclusions (admin.settings): the media users and libraries
// Bloom leaves out of collection, imports, statistics, and catalog reads.

const MAX_EXCLUSION_ENTRIES = 500;
const MAX_EXCLUSION_ID_BYTES = 128;

const exclusionId = z
  .string()
  .min(1)
  .refine((value) => !/\p{Cc}/u.test(value))
  .refine(
    (value) => new TextEncoder().encode(value).length <= MAX_EXCLUSION_ID_BYTES,
  );

const unique = (values: readonly string[]): boolean =>
  new Set(values).size === values.length;

const exclusionList = z
  .array(exclusionId)
  .max(MAX_EXCLUSION_ENTRIES)
  .refine(unique, { error: "duplicate exclusion" });

export const mediaServerExclusionsSchema = z.object({
  media_server_id: z.uuid(),
  excluded_media_user_ids: exclusionList,
  excluded_library_ids: exclusionList,
});

export type MediaServerExclusions = z.output<
  typeof mediaServerExclusionsSchema
>;

// The two lists together may hold at most 500 entries.
export const replaceExclusionsRequestSchema = z
  .strictObject({
    excluded_media_user_ids: exclusionList,
    excluded_library_ids: exclusionList,
  })
  .refine(
    (value) =>
      value.excluded_media_user_ids.length +
        value.excluded_library_ids.length <=
      MAX_EXCLUSION_ENTRIES,
    { error: "at most 500 exclusions in total" },
  );

export type ReplaceExclusionsInput = z.input<
  typeof replaceExclusionsRequestSchema
>;
