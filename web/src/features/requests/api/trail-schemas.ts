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

export const titleTrailSchema = z.object({
  items: z.array(trailItemSchema).max(50),
  truncated: z.boolean(),
});

export type TitleTrail = z.output<typeof titleTrailSchema>;
