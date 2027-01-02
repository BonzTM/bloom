import { z } from "zod/v4";

// Wire contract for `/api/v1/downloaders/clients`, mirroring `DownloadClient` and its
// requests in api/openapi.yaml. Unknown response fields are stripped.
export const downloadClientKindSchema = z.enum([
  "sabnzbd",
  "nzbget",
  "qbittorrent",
]);

export type DownloadClientKind = z.output<typeof downloadClientKindSchema>;

export const downloadClientSchema = z.object({
  id: z.uuid(),
  kind: downloadClientKindSchema,
  name: z.string().min(1),
  address: z.string().min(1),
  username: z.string(),
  has_credential: z.boolean(),
  category: z.string(),
  login_refused: z.boolean(),
  stalled_after_minutes: z.number().int().positive(),
  revision: z.number().int().min(1),
});

export type DownloadClient = z.output<typeof downloadClientSchema>;

export const downloadClientsPageSchema = z.object({
  items: z.array(downloadClientSchema).max(100),
  next_cursor: z.string().max(400),
});

export type DownloadClientsPage = z.output<typeof downloadClientsPageSchema>;

// What a client says about itself. `refuses` is a text, so that a reason of a newer
// server does not hide the answer.
export const downloadClientCheckSchema = z.object({
  version: z.string(),
  categories: z.array(z.string()),
  refuses: z.string().max(100).optional(),
});

export type DownloadClientCheck = z.output<typeof downloadClientCheckSchema>;

// What an operator enters. Without `credential` a stored one stays, and null removes it.
export type DownloadClientInput = Readonly<{
  kind: DownloadClientKind;
  name: string;
  address: string;
  username: string;
  credential?: string | null;
  category: string;
  stalled_after_minutes: number;
}>;
