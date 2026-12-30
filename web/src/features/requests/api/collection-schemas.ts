import { z } from "zod/v4";
import {
  discoverFilterIdSchema,
  metadataCollectionRefSchema,
  metadataDiscoverTitleSchema,
} from "./metadata-schemas.js";

// Wire contract for `/api/v1/metadata/collections/{id}`, mirroring
// `MetadataCollection` in api/openapi.yaml.
export const collectionPartSchema = metadataDiscoverTitleSchema.extend({
  release_date: z.iso.datetime({ offset: true }).optional(),
});

export type CollectionPart = z.output<typeof collectionPartSchema>;

export const metadataCollectionSchema = metadataCollectionRefSchema.extend({
  overview: z.string().max(10_000),
  parts: z.array(collectionPartSchema).max(100),
});

export type MetadataCollection = z.output<typeof metadataCollectionSchema>;

export function collectionPath(id: number): string {
  return `/collections/${String(discoverFilterIdSchema.parse(id))}`;
}
