import { z } from "zod/v4";

// Wire contract for `/api/v1/people`, mirroring `PeopleServersResponse`,
// `LibraryChoicesResponse`, and `PeopleResponse` in api/openapi.yaml. Unknown
// response fields are stripped so the backend can extend payloads safely.
const MAX_PEOPLE = 1000;
const MAX_LIBRARIES = 256;
const MAX_CURSOR_LENGTH = 400;

export const limitBounds = {
  maxSessions: 100,
  minBitrate: 64_000,
  maxBitrate: 2_147_483_647,
} as const;

export const peopleServerIdSchema = z.uuid();
// A media-server user id in the one spelling the server's list uses. Imported
// history may carry the same id without hyphens or in capitals.
export const personIdSchema = z
  .string()
  .regex(
    /^(?:[0-9a-f]{32}|[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12})$/iu,
    "must be a media-server user id",
  )
  .transform((id) =>
    id
      .replaceAll("-", "")
      .toLowerCase()
      .replace(/^(.{8})(.{4})(.{4})(.{4})(.{12})$/u, "$1-$2-$3-$4-$5"),
  );

export const peopleServerSchema = z.object({
  id: peopleServerIdSchema,
  name: z.string().min(1),
  manage_users: z.boolean(),
  set_password: z.boolean(),
});

export type PeopleServer = z.output<typeof peopleServerSchema>;

export const peopleServersPageSchema = z.object({
  items: z.array(peopleServerSchema).max(100),
  next_cursor: z.string().max(MAX_CURSOR_LENGTH),
});

export type PeopleServersPage = z.output<typeof peopleServersPageSchema>;

export const libraryChoicesSchema = z.object({
  items: z
    .array(z.object({ id: z.string().min(1), name: z.string().min(1) }))
    .max(MAX_LIBRARIES),
});

export type LibraryChoice = z.output<
  typeof libraryChoicesSchema
>["items"][number];

export const libraryAccessSchema = z.object({
  all: z.boolean(),
  library_ids: z.array(z.string().min(1)).max(MAX_LIBRARIES),
});

export type LibraryAccess = z.output<typeof libraryAccessSchema>;

export const MAX_ACCESS_DAYS = 3650;

export const expiryActionSchema = z.enum(["disable", "delete"]);

// `skipped`: the person had become an administrator, so Bloom left them alone.
const expirySchema = z.object({
  expires_at: z.iso.datetime({ offset: true }),
  action: expiryActionSchema,
  state: z.enum(["scheduled", "applied", "skipped"]),
  last_error: z.string().optional(),
});

export type PersonExpiry = z.output<typeof expirySchema>;

export const personExpiryRequestSchema = z.strictObject({
  expires_at: z.iso.datetime({ offset: true }),
  action: expiryActionSchema,
});

export type PersonExpiryRequest = z.output<typeof personExpiryRequestSchema>;

export const personSchema = z.object({
  id: personIdSchema,
  name: z.string().min(1),
  administrator: z.boolean(),
  disabled: z.boolean(),
  last_seen_at: z.iso.datetime({ offset: true }).optional(),
  library_access: libraryAccessSchema,
  // A block list on the media server; it overrides library_access.
  blocked_library_ids: z.array(z.string().min(1)).max(MAX_LIBRARIES).optional(),
  allow_downloads: z.boolean(),
  allow_live_tv: z.boolean(),
  max_active_sessions: z.number().int().min(0),
  remote_bitrate_limit: z.number().int().min(0),
  expiry: expirySchema.optional(),
  account: z.object({ id: z.uuid(), username: z.string().min(1) }).optional(),
});

export type Person = z.output<typeof personSchema>;

export const peopleSchema = z.object({
  items: z.array(personSchema).max(MAX_PEOPLE),
  skipped: z.number().int().min(0),
});

export type People = z.output<typeof peopleSchema>;

// Zero means no limit for sessions and bitrate.
export const limitsSchema = z.strictObject({
  allow_downloads: z.boolean(),
  allow_live_tv: z.boolean(),
  max_active_sessions: z.number().int().min(0).max(limitBounds.maxSessions),
  remote_bitrate_limit: z.number().int().min(0).max(limitBounds.maxBitrate),
});

export type Limits = z.output<typeof limitsSchema>;

// `UpdatePersonRequest`: what is left out stays as it is.
export const personChangeSchema = limitsSchema
  .partial()
  .extend({
    disabled: z.boolean().optional(),
    library_access: libraryAccessSchema.optional(),
  })
  .refine((change) => Object.keys(change).length > 0);

export type PersonChange = z.output<typeof personChangeSchema>;
