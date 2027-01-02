import { z } from "zod/v4";
import { indexerProtocolSchema } from "./indexer-schemas.js";

// Wire contract for `/api/v1/indexers/searches`, mirroring `ReleaseQuery`, `ReleaseSearch`
// and `Release` in api/openapi.yaml.
export const MAX_TEXT_BYTES = 200;
export const MAX_NUMBER = 100_000;

const numberSchema = z.number().int().min(0).max(MAX_NUMBER);

export const releaseQuerySchema = z.object({
  kind: z.enum(["text", "movie", "series"]),
  text: z.string().max(MAX_TEXT_BYTES).optional(),
  year: z.number().int().optional(),
  imdb_id: z.string().max(20).optional(),
  tmdb_id: z.string().max(20).optional(),
  tvdb_id: z.string().max(20).optional(),
  season: numberSchema.optional(),
  episode: numberSchema.optional(),
});

export type ReleaseQuery = z.output<typeof releaseQuerySchema>;

const siteSchema = z.object({
  id: z.uuid(),
  name: z.string().min(1),
  // A text, so that a state of a newer server does not hide the search.
  state: z.string().min(1).max(100),
  reason: z.string().max(100).optional(),
  host: z.string().max(253).optional(),
  until: z.iso.datetime().optional(),
  found: z.number().int().min(0),
  skipped: z.record(z.string(), z.number().int().min(1)),
});

export type SearchedSite = z.output<typeof siteSchema>;

export const releaseSearchSchema = z.object({
  id: z.uuid(),
  query: releaseQuerySchema,
  // From then on the server has no results any more.
  expires_at: z.iso.datetime(),
  finished: z.boolean(),
  found: z.number().int().min(0),
  sites: z.array(siteSchema),
});

export type ReleaseSearch = z.output<typeof releaseSearchSchema>;

const releaseSchema = z.object({
  id: z.string().min(1).max(100),
  site_name: z.string().min(1),
  protocol: indexerProtocolSchema,
  title: z.string(),
  size: z.number().int().min(1).optional(),
  published_at: z.iso.datetime().optional(),
  seeders: z.number().int().min(0).optional(),
  // Somebody said that nobody may send it.
  blocked: z.boolean().optional(),
});

export type Release = z.output<typeof releaseSchema>;

// What a torrent site has instead of a file.
export const releaseMagnetSchema = z.object({
  magnet: z.string().regex(/^magnet:\?/u),
});

export const releasesPageSchema = z.object({
  items: z.array(releaseSchema).max(100),
  next_cursor: z.string().max(400),
});

export type ReleasesPage = z.output<typeof releasesPageSchema>;
