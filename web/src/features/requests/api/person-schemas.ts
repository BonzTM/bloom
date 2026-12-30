import { z } from "zod/v4";
import {
  discoverFilterIdSchema,
  metadataDiscoverTitleSchema,
} from "./metadata-schemas.js";

// Wire contract for `/api/v1/metadata/people/{id}`, mirroring
// `MetadataPerson` in api/openapi.yaml.
const isoDateTime = z.iso.datetime({ offset: true });
const roles = z.array(z.string().min(1).max(500)).max(5);

export const personCreditSchema = metadataDiscoverTitleSchema.extend({
  characters: roles,
  jobs: roles,
  release_date: isoDateTime.optional(),
  popularity: z.number().min(0),
});

export type PersonCredit = z.output<typeof personCreditSchema>;

export const metadataPersonSchema = z.object({
  id: discoverFilterIdSchema,
  name: z.string().min(1).max(500),
  biography: z.string().max(20_000),
  known_for_department: z.string().max(100),
  birthplace: z.string().max(500),
  profile_path: z.string().max(500),
  imdb_id: z.string().regex(/^(nm[0-9]{1,12})?$/),
  birthday: isoDateTime.optional(),
  deathday: isoDateTime.optional(),
  known_for: z.array(metadataDiscoverTitleSchema).max(10),
  credits: z.array(personCreditSchema).max(200),
});

export type MetadataPerson = z.output<typeof metadataPersonSchema>;

export function personPath(id: number): string {
  return `/people/${String(id)}`;
}

// The identifier in a page address, or nothing when it is not canonical.
export function readEntityId(raw: string): number | undefined {
  const parsed = discoverFilterIdSchema.safeParse(
    /^[1-9][0-9]*$/.test(raw) ? Number(raw) : undefined,
  );
  return parsed.success ? parsed.data : undefined;
}
