import { z } from "zod/v4";
import { mediaKindSchema } from "./requests-schemas.js";
import { metadataReleaseTypeSchema } from "./metadata-schemas.js";

// Wire contract for `/api/v1/calendar`, mirroring `CalendarResponse` in
// api/openapi.yaml. A day stays the text that the server sent: as a moment it
// would move to the day before in every time zone west of UTC.
const isoDateTime = z.iso.datetime({ offset: true });

export const calendarEntrySchema = z.object({
  day: z.iso.date(),
  release_type: z.enum([...metadataReleaseTypeSchema.options, "episode"]),
  kind: mediaKindSchema,
  provider_id: z.string().min(1).max(20),
  title: z.string().min(1).max(500),
  poster_path: z.string().max(500),
  episode: z
    .object({
      season_number: z.number().int().min(0),
      episode_number: z.number().int().min(0),
      name: z.string().max(500),
    })
    .nullable(),
});

export type CalendarEntry = z.output<typeof calendarEntrySchema>;

export const calendarSchema = z.object({
  items: z.array(calendarEntrySchema).max(5000),
  truncated: z.boolean(),
  read_at: isoDateTime.nullable(),
  failure: z.enum(["not_configured", "unauthorized", "unavailable"]).nullable(),
  left_out: z.number().int().min(0),
  skipped: z.number().int().min(0),
});

export type Calendar = z.output<typeof calendarSchema>;
