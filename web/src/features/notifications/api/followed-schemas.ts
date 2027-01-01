import { z } from "zod/v4";
import { metadataDiscoverTitleSchema } from "../../requests/api/metadata-schemas.js";
import { mediaKindSchema } from "../../requests/api/requests-schemas.js";
import { titleProviderIdSchema } from "./notification-schemas.js";

// Wire contract for `/api/v1/me/followed-titles`, mirroring `FollowedTitle`,
// `FollowedTitleMeaning` and `FollowedTitlesPage` in api/openapi.yaml.
const MAX_PAGE_ITEMS = 50;
const MAX_CURSOR = 200;

// A title that an entry means. Its name is empty when it could not be read, and
// its state is right also then.
export const followedMeaningSchema = metadataDiscoverTitleSchema
  .pick({
    kind: true,
    provider: true,
    provider_id: true,
    year: true,
    poster_path: true,
    request_state: true,
    availability: true,
  })
  .extend({ title: z.string().max(500) });

export type FollowedMeaning = z.output<typeof followedMeaningSchema>;

export const followedTitleSchema = z.object({
  provider: z.literal("tmdb"),
  provider_id: titleProviderIdSchema,
  // Null while it is not known which title is meant; it counts for both.
  kind: mediaKindSchema.nullable(),
  followed_at: z.iso.datetime({ offset: true }),
  // What the entry means: one title, or both while the kind is not known.
  titles: z.array(followedMeaningSchema).min(1).max(2),
});

export type FollowedTitle = z.output<typeof followedTitleSchema>;

export const followedTitlesPageSchema = z.object({
  items: z.array(followedTitleSchema).max(MAX_PAGE_ITEMS),
  next_cursor: z.string().max(MAX_CURSOR),
});

export type FollowedTitlesPage = z.output<typeof followedTitlesPageSchema>;

export const followedCursorSchema = z.string().min(1).max(MAX_CURSOR);

export const followedKindsSchema = z.array(mediaKindSchema).min(1).max(2);
