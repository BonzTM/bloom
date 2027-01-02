import { z } from "zod/v4";

// Wire contract for `/api/v1/indexers/sites`, mirroring `IndexerSite` and its requests
// in api/openapi.yaml. Unknown response fields are stripped.
export const MAX_DAILY_LIMIT = 1_000_000;
export const MAX_HOSTS = 20;

export const indexerProtocolSchema = z.enum(["newznab", "torznab"]);

export type IndexerProtocol = z.output<typeof indexerProtocolSchema>;

const dailyLimitSchema = z.number().int().min(1).max(MAX_DAILY_LIMIT);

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
  revision: z.number().int().min(1),
});

export type IndexerSite = z.output<typeof indexerSiteSchema>;

export const indexerSitesPageSchema = z.object({
  items: z.array(indexerSiteSchema).max(100),
  next_cursor: z.string().max(400),
});

export type IndexerSitesPage = z.output<typeof indexerSitesPageSchema>;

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
