import { z } from "zod/v4";

// Where the viewer can open a title or item in a media server's own client,
// mirroring `WatchLinks` in api/openapi.yaml. Only web addresses are ever
// turned into a link.
const MAX_LINKS = 100;

export const watchLinkSchema = z.object({
  server_name: z.string().min(1),
  url: z.url({ protocol: /^https?$/u }),
});

export type WatchLink = z.output<typeof watchLinkSchema>;

export const watchLinksSchema = z.array(watchLinkSchema).max(MAX_LINKS);
