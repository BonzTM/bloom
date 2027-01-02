import { z } from "zod/v4";

// Wire contract for `/api/v1/indexers/sites`, mirroring `IndexerSite` and its requests
// in api/openapi.yaml. Unknown response fields are stripped.
export const MAX_DAILY_LIMIT = 1_000_000;
export const MAX_HOSTS = 20;

export const indexerProtocolSchema = z.enum(["newznab", "torznab"]);

export type IndexerProtocol = z.output<typeof indexerProtocolSchema>;

const dailyLimitSchema = z.number().int().min(1).max(MAX_DAILY_LIMIT);

// Why the last calls of a site failed, and when Bloom itself calls it again.
const indexerFailureSchema = z.object({
  reason: z.string().min(1).max(100),
  host: z.string().max(253).optional(),
  since: z.iso.datetime(),
  wait_until: z.iso.datetime(),
});

export type IndexerFailure = z.output<typeof indexerFailureSchema>;

// Why a site is not on the definition of the set in use. It works with its copy.
const definitionUpdateSchema = z.object({
  state: z.string(),
  version: z.string(),
  source: z.string().optional(),
  reason: z.string().optional(),
  host: z.string().optional(),
  address: z.string().optional(),
  next_at: z.iso.datetime({ offset: true }).optional(),
});

export type DefinitionUpdate = z.output<typeof definitionUpdateSchema>;

const siteDefinitionSchema = z.object({
  id: z.string().min(1),
  settings: z.record(z.string(), z.string()),
  // The names of the secret settings that are stored.
  stored_settings: z.array(z.string()),
  needs_newer_version: z.boolean().optional(),
  update: definitionUpdateSchema.optional(),
  uses_helper: z.boolean().optional(),
});

export const indexerSiteSchema = z.object({
  id: z.uuid(),
  protocol: indexerProtocolSchema,
  name: z.string().min(1),
  address: z.string().min(1),
  has_api_key: z.boolean(),
  allowed_hosts: z.array(z.string()).max(MAX_HOSTS),
  searches_per_day: dailyLimitSchema.optional(),
  fetches_per_day: dailyLimitSchema.optional(),
  // A text, so that a kind of a newer server does not hide the site.
  media_kinds: z.array(z.string().max(100)).max(50),
  enabled: z.boolean(),
  failure: indexerFailureSchema.optional(),
  revision: z.number().int().min(1),
  // Absent for a site with an API.
  definition: siteDefinitionSchema.optional(),
});

export type IndexerSite = z.output<typeof indexerSiteSchema>;

export const indexerSitesPageSchema = z.object({
  items: z.array(indexerSiteSchema).max(100),
  next_cursor: z.string().max(400),
});

export type IndexerSitesPage = z.output<typeof indexerSitesPageSchema>;

// Wire contract for `/api/v1/indexers/definitions`: how Bloom reads sites without an API.
export const MAX_DEFINITION_FILE_BYTES = 16 * 1024 * 1024;

const countSchema = z.number().int().min(0);
const momentSchema = z.iso.datetime({ offset: true });

const definitionSetSchema = z.object({
  uploaded: z.boolean(),
  is_default: z.boolean(),
  address: z.string().optional(),
  version: z.string(),
  published_at: momentSchema.optional(),
  license: z.string().optional(),
  added_at: momentSchema,
  definitions: countSchema,
  unreadable: countSchema,
  problems: z
    .array(z.object({ site_id: z.string(), problem: z.string() }))
    .max(100),
});

export type DefinitionSet = z.output<typeof definitionSetSchema>;

export const definitionStateSchema = z.object({
  source: z.object({
    address: z.string().min(1),
    allowed_hosts: z.array(z.string()).max(MAX_HOSTS),
    is_default: z.boolean(),
  }),
  loading: z.boolean(),
  // Bloom asks for a newer set now.
  looking: z.boolean().optional(),
  failure: z
    .object({ message: z.string(), retry_at: momentSchema.optional() })
    .optional(),
  set: definitionSetSchema.optional(),
  // The set that one can go back to.
  before: z
    .object({
      id: z.uuid(),
      uploaded: z.boolean(),
      is_default: z.boolean(),
      address: z.string().optional(),
      version: z.string(),
      published_at: momentSchema.optional(),
      added_at: momentSchema,
      sites: countSchema,
    })
    .optional(),
});

export type DefinitionSetBefore = NonNullable<
  z.output<typeof definitionStateSchema>["before"]
>;

export type DefinitionState = z.output<typeof definitionStateSchema>;

// Null is the public source.
export type DefinitionSourceInput = Readonly<{
  address: string | null;
  allowed_hosts: readonly string[];
}>;

// What a person has read in a picture, with its ticket.
export type PictureAnswer = Readonly<{ ticket: string; answer: string }>;

// What an operator enters. Without `api_key` a stored key stays, and null removes it.
export type IndexerSiteInput = Readonly<{
  name: string;
  address: string;
  allowed_hosts: readonly string[];
  searches_per_day: number | null;
  fetches_per_day: number | null;
  // Sends a login once more that the site has refused.
  confirm_login?: true;
  picture?: PictureAnswer;
}> &
  (
    | Readonly<{ protocol: IndexerProtocol; api_key?: string | null }>
    | Readonly<{
        definition_id: string;
        // The one of the form, so that no secret goes to another definition.
        definition_checksum: string;
        // Only what changed. Null takes a setting away.
        settings: Readonly<Record<string, string | null>>;
        use_helper: boolean;
      }>
  );

// The sites without an API that Bloom knows. One with a problem cannot be added yet.
export const availableSiteSchema = z.object({
  id: z.string().min(1),
  name: z.string().min(1),
  type: z.string().optional(),
  language: z.string().optional(),
  description: z.string().optional(),
  media_kinds: z.array(z.string()),
  // The definition says that the site can have a bot check.
  may_need_helper: z.boolean().optional(),
  problem: z.string().optional(),
});

export type AvailableSite = z.output<typeof availableSiteSchema>;

export const availableSitesSchema = z.object({
  items: z.array(availableSiteSchema).max(6_000),
});

// The text of a definition comes from outside. The server leaves only words and links.
const notePartSchema = z.object({
  text: z.string(),
  url: z.url({ protocol: /^https?$/ }).optional(),
  host: z.string().optional(),
});

const siteSettingSchema = z.object({
  name: z.string().min(1),
  type: z.string(),
  label: z.string(),
  secret: z.boolean(),
  default: z.string().optional(),
  options: z
    .array(z.object({ value: z.string(), label: z.string() }))
    .optional(),
  note: z.array(notePartSchema).optional(),
});

export type NotePart = z.output<typeof notePartSchema>;
export type SiteSetting = z.output<typeof siteSettingSchema>;

export const siteFormSchema = availableSiteSchema.extend({
  definition_checksum: z.string().min(1),
  addresses: z.array(z.string()),
  takes_helper: z.boolean().optional(),
  settings: z.array(siteSettingSchema),
});

export type SiteFormFields = z.output<typeof siteFormSchema>;

// Wire contract for `/api/v1/indexers/helper`: the helper that passes bot checks. It has no
// `helper` while there is none.
export const helperStateSchema = z.object({
  helper: z
    .object({
      id: z.uuid(),
      address: z.string().min(1),
      changed_at: momentSchema,
    })
    .optional(),
  // Only after a save.
  version: z.string().max(200).optional(),
});

export type HelperState = z.output<typeof helperStateSchema>;
export type Helper = NonNullable<HelperState["helper"]>;
