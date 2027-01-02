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

const removalWaySchema = z.enum(["keep_files", "pause", "delete_files"]);

// What a person chose. Files go only with the fingerprint of the question about them.
export type RemovalChoice =
  | Readonly<{ way: "keep_files" | "pause" }>
  | Readonly<{ way: "delete_files"; fingerprint: string }>;

// What the removal of a job would mean. Without a way, Bloom can do nothing with it now.
export const removalPlanSchema = z.object({
  way: removalWaySchema.optional(),
  refusal: z.string().optional(),
  size: z.number().nonnegative().optional(),
  folder: z.string().optional(),
  // The files are in a folder with the name of the job inside of `folder`.
  inside: z.boolean().optional(),
  // What the site asks of who downloads the torrent, and what the torrent has.
  seeding: z
    .object({
      asked_minutes: z.number().int().nonnegative().optional(),
      asked_ratio: z.number().nonnegative().optional(),
      minutes: z.number().int().nonnegative(),
      ratio: z.number().nonnegative(),
    })
    .optional(),
  // What would be gone with its files, or why they must stay. Without it, the client cannot
  // delete the files of one job alone.
  deletion: z
    .object({
      refusal: z.string().optional(),
      fingerprint: z.string().optional(),
      // They go to the trash of the client, where they still take space.
      trash: z.boolean().optional(),
      count: z.number().int().nonnegative().optional(),
      size: z.number().nonnegative().optional(),
      files: z
        .array(z.object({ path: z.string(), size: z.number().nonnegative() }))
        .optional(),
    })
    .optional(),
});

export type RemovalPlan = z.output<typeof removalPlanSchema>;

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
  // "paused" is Bloom itself: it paused the job and follows it no more. "files_deleted" is a job
  // whose files are gone with it. Later
  // versions can add values.
  handled_how: z.string().optional(),
  // Bloom took the job out of its client. Its files are there.
  removed_at: z.iso.datetime({ offset: true }).optional(),
  // What happened to its files with the job: "files_deleted" or "files_trashed", also after a retry.
  files_gone: z.string().optional(),
  // Nobody knows whether its files were deleted with it.
  files_unclear: z.boolean().optional(),
  // A removal without an answer.
  removal: z
    .object({
      // A newer version can have left another word, and the list still opens.
      way: z.string(),
      state: z.enum(["running", "unclear", "failed"]),
    })
    .optional(),
  // Only for one that failed or is missing: whether a retry can work, or why not.
  retry: z.string().optional(),
  // Nobody can send the release now.
  blocked: z.boolean().optional(),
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

// A release that nobody can send, until somebody unblocks it.
export const blockedReleaseSchema = z.object({
  id: z.uuid(),
  name: z.string(),
  site_name: z.string(),
  protocol: indexerProtocolSchema,
  blocked_by: z.string().optional(),
  blocked_at: z.iso.datetime({ offset: true }),
});

export type BlockedRelease = z.output<typeof blockedReleaseSchema>;

export const blockedPageSchema = z.object({
  items: z.array(blockedReleaseSchema).max(100),
  next_cursor: z.string().max(400),
});

export type BlockedPage = z.output<typeof blockedPageSchema>;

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
