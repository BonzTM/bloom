import { z } from "zod/v4";
import {
  discoverFilterIdSchema,
  MAX_DISCOVER_CURSOR_LENGTH,
  metadataDiscoverTitleSchema,
} from "./metadata-schemas.js";

// Wire contract for `/api/v1/metadata/search`, mirroring
// `MetadataSearchResponse` in api/openapi.yaml.
export const personMatchSchema = z.object({
  id: discoverFilterIdSchema,
  name: z.string().min(1).max(500),
  known_for_department: z.string().max(100),
  profile_path: z.string().max(500),
  known_for: z.array(z.string().min(1).max(500)).max(3),
});

export type PersonMatch = z.output<typeof personMatchSchema>;

export const metadataSearchResponseSchema = z.object({
  items: z.array(metadataDiscoverTitleSchema).max(100),
  people: z.array(personMatchSchema).max(100),
  next_cursor: z.string().max(MAX_DISCOVER_CURSOR_LENGTH),
});

export type MetadataSearchResponse = z.output<
  typeof metadataSearchResponseSchema
>;

// What a search is limited to; without one it finds everything.
export const searchKindSchema = z.enum(["movie", "series", "person"]);

export type SearchKind = z.output<typeof searchKindSchema>;
