import { z } from "zod/v4";
import { requestStatusSchema } from "./requests-schemas.js";

// Wire contract for the trail of a title, mirroring `TitleTrail` in
// api/openapi.yaml. Without `requests.approve` the server leaves out the
// connections and the requester.
const isoDateTime = z.iso.datetime({ offset: true });

export const trailStepSchema = z.object({
  step: z.enum([
    "requested",
    "approved",
    "sent",
    "send_failed",
    "no_download",
    "check_failed",
    "available",
    "failed",
    "declined",
    "cancelled",
    "closed",
  ]),
  at: isoDateTime.optional(),
  last_at: isoDateTime.optional(),
  failure: z
    .enum([
      "unreachable",
      "unauthorized",
      "refused",
      "not_found",
      "malformed",
      "internal",
    ])
    .optional(),
  connection: z
    .object({
      kind: z.enum(["download_manager", "media_server"]),
      id: z.uuid(),
      name: z.string().max(500),
    })
    .optional(),
});

export type TrailStep = z.output<typeof trailStepSchema>;

const trailItemSchema = z.object({
  request_id: z.uuid(),
  title: z.string().min(1).max(4096),
  year: z.number().int().min(0),
  requester_username: z.string().max(500).optional(),
  status: requestStatusSchema,
  seasons: z.array(z.number().int().min(0)),
  steps: z.array(trailStepSchema),
});

export type TrailItem = z.output<typeof trailItemSchema>;

export const trailDownloadStepSchema = z.object({
  step: z.enum([
    "download_waits",
    "download_sent",
    "download_not_sent",
    "download_unclear",
    "download_runs",
    "download_finished",
    "download_failed",
    "download_stopped",
    "download_missing",
    "download_removed",
    "download_removed_with_files",
    "download_removed_to_trash",
    "download_handled",
    "download_paused",
    "download_retried",
    "download_blocked",
    "download_given_up",
  ]),
  at: isoDateTime.optional(),
  last_at: isoDateTime.optional(),
  failure: trailStepSchema.shape.failure,
  connection: z
    .object({
      kind: z.enum(["download_client", "indexer_site"]),
      id: z.string().max(100),
      name: z.string().max(500),
    })
    .optional(),
});

export type TrailDownloadStep = z.output<typeof trailDownloadStepSchema>;

const trailDownloadSchema = z.object({
  id: z.uuid().optional(),
  title: z.string().max(4096),
  year: z.number().int().min(0),
  season: z.number().int().min(0).optional(),
  episode: z.number().int().min(0).optional(),
  release: z.string().max(4096).optional(),
  folder: z.string().max(8192).optional(),
  steps: z.array(trailDownloadStepSchema),
});

export type TrailDownload = z.output<typeof trailDownloadSchema>;

export const titleTrailSchema = z.object({
  items: z.array(trailItemSchema).max(50),
  truncated: z.boolean(),
  downloads: z.array(trailDownloadSchema).max(50),
  downloads_truncated: z.boolean(),
});

export type TitleTrail = z.output<typeof titleTrailSchema>;
