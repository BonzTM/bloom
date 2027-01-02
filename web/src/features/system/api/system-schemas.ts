import { z } from "zod/v4";

// Wire contract for `GET /api/v1/version`. Unknown fields are stripped rather
// than rejected so the backend can extend the payload without breaking the UI.
export const versionInfoSchema = z.object({
  name: z.literal("bloom"),
  version: z.string().max(200),
  commit: z.string().max(200),
});

// Wire contract for `GET /api/v1/connections`. `kind` and `failure` are codes that a
// newer server can extend. One connection of a new kind must not hide the others.
const connectionSchema = z.object({
  kind: z.string().max(100),
  id: z.uuid(),
  name: z.string(),
  status: z.enum(["unchecked", "ok", "failed"]),
  checked_at: z.iso.datetime().optional(),
  failed_since: z.iso.datetime().optional(),
  failure: z.string().max(100).optional(),
});

export const connectionsSchema = z.object({
  items: z.array(connectionSchema),
});

export type Connection = z.output<typeof connectionSchema>;
export type Connections = z.output<typeof connectionsSchema>;

// Wire contract for `GET /api/v1/alerts`. A newer server can send other kinds and
// reasons.
const alertSchema = z.object({
  id: z.uuid(),
  kind: z.string().max(100),
  name: z.string(),
  reason: z.string().max(100),
  since: z.iso.datetime(),
  opened_at: z.iso.datetime(),
  quiet: z.boolean(),
});

export const alertsSchema = z.object({ items: z.array(alertSchema) });

export type Alert = z.output<typeof alertSchema>;
export type Alerts = z.output<typeof alertsSchema>;

export type VersionInfo = z.output<typeof versionInfoSchema>;
