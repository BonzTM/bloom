import { z } from "zod/v4";
import { downloadClientKindSchema } from "../../download-clients/api/download-client-schemas.js";
import { indexerProtocolSchema } from "../../indexers/api/indexer-schemas.js";

// Wire contract for `/api/v1/downloaders/downloads`, mirroring `Download` in
// api/openapi.yaml. Unknown response fields are stripped.
const jobSchema = z.object({
  state: z.enum([
    "queued",
    "downloading",
    "paused",
    "processing",
    "finished",
    "needs_attention",
    "failed",
    "unknown",
  ]),
  client_state: z.string().optional(),
  size: z.number().nonnegative().optional(),
  left: z.number().nonnegative(),
  location: z.string().optional(),
  failure: z.string().optional(),
  ended_at: z.iso.datetime({ offset: true }).optional(),
  problem: z.string().optional(),
  seen_at: z.iso.datetime({ offset: true }),
});

export const downloadSchema = z.object({
  id: z.uuid(),
  phase: z.enum([
    "waiting",
    "sending",
    "uncertain",
    "following",
    "failed",
    "given_up",
  ]),
  reason: z.string().optional(),
  sent_by: z.string().optional(),
  client: z.object({
    id: z.uuid(),
    name: z.string(),
    kind: downloadClientKindSchema,
    removed: z.boolean(),
  }),
  category: z.string(),
  // What to look for at the client.
  job_name: z.string(),
  release: z.object({
    name: z.string(),
    site_name: z.string(),
    protocol: indexerProtocolSchema,
    size: z.number().nonnegative().optional(),
  }),
  title: z
    .object({
      name: z.string().optional(),
      year: z.number().int().optional(),
      season: z.number().int().optional(),
      episode: z.number().int().optional(),
    })
    .optional(),
  job: jobSchema.optional(),
  // No byte came for the time that the client has in its settings.
  stalled: z.boolean().optional(),
  idle_seconds: z.number().nonnegative().optional(),
  last_byte_at: z.iso.datetime({ offset: true }).optional(),
  missing_since: z.iso.datetime({ offset: true }).optional(),
  ended_at: z.iso.datetime({ offset: true }).optional(),
  // It finished 14 days ago, and nobody handled it.
  leftover: z.boolean().optional(),
  handled_at: z.iso.datetime({ offset: true }).optional(),
  next_try_at: z.iso.datetime({ offset: true }).optional(),
  sent_at: z.iso.datetime({ offset: true }).optional(),
  created_at: z.iso.datetime({ offset: true }),
});

export type Download = z.output<typeof downloadSchema>;

export const downloadsPageSchema = z.object({
  items: z.array(downloadSchema).max(100),
  next_cursor: z.string().max(400),
});

export type DownloadsPage = z.output<typeof downloadsPageSchema>;

export const targetsPageSchema = z.object({
  items: z
    .array(
      z.object({
        id: z.uuid(),
        name: z.string(),
        protocol: indexerProtocolSchema,
      }),
    )
    .max(100),
});

// A client that a release can go to.
export type DownloadTarget = z.output<
  typeof targetsPageSchema
>["items"][number];

export const DOWNLOAD_VIEWS = ["attention", "running", "ended"] as const;

export type DownloadView = (typeof DOWNLOAD_VIEWS)[number];
