import { z } from "zod/v4";
import { metadataDiscoverTitleSchema } from "../../requests/api/metadata-schemas.js";
import { mediaKindSchema } from "../../requests/api/requests-schemas.js";
import { titleProviderIdSchema } from "./notification-schemas.js";

// Wire contract for `/api/v1/me/followed-titles`, mirroring `FollowedTitle`
// and `FollowedTitlesPage` in api/openapi.yaml.
const MAX_PAGE_ITEMS = 50;
const MAX_CURSOR = 200;

export const followedTitleSchema = z.object({
  provider: z.literal("tmdb"),
  provider_id: titleProviderIdSchema,
  // Null while it is not known which title is meant; it counts for both.
  kind: mediaKindSchema.nullable(),
  followed_at: z.iso.datetime({ offset: true }),
  // What the entry can mean. Empty when the names could not be read.
  titles: z.array(metadataDiscoverTitleSchema).max(2),
});

export type FollowedTitle = z.output<typeof followedTitleSchema>;

export const followedTitlesPageSchema = z.object({
  items: z.array(followedTitleSchema).max(MAX_PAGE_ITEMS),
  next_cursor: z.string().max(MAX_CURSOR),
});

export type FollowedTitlesPage = z.output<typeof followedTitlesPageSchema>;

export const followedCursorSchema = z.string().min(1).max(MAX_CURSOR);

export const followedKindsSchema = z.array(mediaKindSchema).min(1).max(2);
