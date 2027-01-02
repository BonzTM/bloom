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
  failure: z
    .object({ message: z.string(), retry_at: momentSchema.optional() })
    .optional(),
  set: definitionSetSchema.optional(),
});

export type DefinitionState = z.output<typeof definitionStateSchema>;

// Null is the public source.
export type DefinitionSourceInput = Readonly<{
  address: string | null;
  allowed_hosts: readonly string[];
}>;

// What an operator enters. Without `api_key` a stored key stays, and null removes it.
export type IndexerSiteInput = Readonly<{
  protocol: IndexerProtocol;
  name: string;
  address: string;
  api_key?: string | null;
  allowed_hosts: readonly string[];
  searches_per_day: number | null;
  fetches_per_day: number | null;
}>;
