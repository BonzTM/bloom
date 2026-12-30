import { z } from "zod/v4";
import {
  discoverFilterIdSchema,
  metadataCompanySchema,
} from "./metadata-schemas.js";
import type { MediaKind } from "./requests-schemas.js";

// The filters of `/api/v1/metadata/discover/{movies,series}`, mirroring
// their parameters in api/openapi.yaml. The page address uses the same
// names, so one codec serves the address and the request.
export const MAX_FILTER_GENRES = 10;
export const MAX_FILTER_PROVIDERS = 20;
export const MIN_FILTER_YEAR = 1870;
export const MAX_FILTER_YEAR = 2100;
export const MAX_FILTER_RUNTIME = 1000;

export const browseSortSchema = z.enum([
  "popularity",
  "rating",
  "release_date",
  "title",
]);

export type BrowseSort = z.output<typeof browseSortSchema>;

export type BrowseFilter = Readonly<{
  genres: readonly number[];
  yearFrom?: number | undefined;
  yearTo?: number | undefined;
  language?: string | undefined;
  rating?: number | undefined;
  runtimeMin?: number | undefined;
  runtimeMax?: number | undefined;
  providers: readonly number[];
  region?: string | undefined;
  studio?: number | undefined;
  network?: number | undefined;
  keyword?: number | undefined;
  sort: BrowseSort;
}>;

export const EMPTY_FILTER: BrowseFilter = {
  genres: [],
  providers: [],
  sort: "popularity",
};

const languageSchema = z.string().regex(/^[a-z]{2}$/);
export const regionSchema = z.string().regex(/^[A-Z]{2}$/);

// Reads a filter from an address or a form. An address is typed by hand and
// shared, so a value the server would refuse is dropped, not an error.
export function readBrowseFilter(
  kind: MediaKind,
  params: URLSearchParams,
): BrowseFilter {
  const years = readRange(params, "year", MIN_FILTER_YEAR, MAX_FILTER_YEAR);
  const runtime = readRange(params, "runtime", 1, MAX_FILTER_RUNTIME);
  const providers = readIds(params, "providers", MAX_FILTER_PROVIDERS);
  return {
    genres: readIds(params, "genres", MAX_FILTER_GENRES),
    yearFrom: years.low,
    yearTo: years.high,
    language: readText(params, "language", languageSchema),
    rating: readNumber(params, "rating", 1, 10),
    runtimeMin: runtime.low,
    runtimeMax: runtime.high,
    providers,
    // A region means nothing without a provider to look for in it.
    region:
      providers.length === 0
        ? undefined
        : readText(params, "region", regionSchema),
    studio: kind === "movie" ? readId(params, "studio") : undefined,
    network: kind === "series" ? readId(params, "network") : undefined,
    keyword: readId(params, "keyword"),
    sort: readText(params, "sort", browseSortSchema) ?? "popularity",
  };
}

// The filter as query parameters, in one fixed order so equal filters have
// equal addresses and cache keys. Defaults are left out.
export function browseParams(filter: BrowseFilter): URLSearchParams {
  const params = new URLSearchParams();
  const set = (name: string, value: string | number | undefined): void => {
    if (value !== undefined && value !== "") {
      params.set(name, String(value));
    }
  };
  set("genres", filter.genres.join(","));
  set("year_from", filter.yearFrom);
  set("year_to", filter.yearTo);
  set("language", filter.language);
  set("rating", filter.rating);
  set("runtime_min", filter.runtimeMin);
  set("runtime_max", filter.runtimeMax);
  set("providers", filter.providers.join(","));
  set("region", filter.providers.length === 0 ? undefined : filter.region);
  set("studio", filter.studio);
  set("network", filter.network);
  set("keyword", filter.keyword);
  set("sort", filter.sort === "popularity" ? undefined : filter.sort);
  return params;
}

const BROWSE_PATHS: Readonly<Record<MediaKind, string>> = {
  movie: "/movies",
  series: "/series",
};

// The browse page of a kind, narrowed by any filters given.
export function browseTitlesPath(
  kind: MediaKind,
  filter: Partial<BrowseFilter> = {},
): string {
  const query = browseParams({ ...EMPTY_FILTER, ...filter }).toString();
  return query === "" ? BROWSE_PATHS[kind] : `${BROWSE_PATHS[kind]}?${query}`;
}

function readNumber(
  params: URLSearchParams,
  name: string,
  min: number,
  max: number,
): number | undefined {
  const raw = params.get(name)?.trim() ?? "";
  if (!/^[1-9][0-9]{0,9}$/.test(raw)) {
    return undefined;
  }
  const value = Number(raw);
  return value >= min && value <= max ? value : undefined;
}

function readRange(
  params: URLSearchParams,
  name: "year" | "runtime",
  min: number,
  max: number,
): Readonly<{ low: number | undefined; high: number | undefined }> {
  const [lowName, highName] =
    name === "year" ? ["year_from", "year_to"] : ["runtime_min", "runtime_max"];
  const low = readNumber(params, lowName, min, max);
  const high = readNumber(params, highName, min, max);
  return low !== undefined && high !== undefined && low > high
    ? { low, high: undefined }
    : { low, high };
}

function readId(params: URLSearchParams, name: string): number | undefined {
  const parsed = discoverFilterIdSchema.safeParse(Number(params.get(name)));
  return parsed.success ? parsed.data : undefined;
}

// A comma-separated list, or one entry per checkbox when a form repeats the
// name. Sorted without repeats, as the server reads it.
function readIds(
  params: URLSearchParams,
  name: string,
  max: number,
): readonly number[] {
  const ids = params
    .getAll(name)
    .flatMap((value) => value.split(","))
    .map((value) => discoverFilterIdSchema.safeParse(Number(value)))
    .flatMap((parsed) => (parsed.success ? [parsed.data] : []));
  return [...new Set(ids)].sort((a, b) => a - b).slice(0, max);
}

function readText<T extends string>(
  params: URLSearchParams,
  name: string,
  schema: z.ZodType<T>,
): T | undefined {
  const parsed = schema.safeParse(params.get(name));
  return parsed.success ? parsed.data : undefined;
}

// The choices the filters offer, mirroring `MetadataWatchRegionsResponse`,
// `MetadataWatchProvidersResponse`, and `MetadataNamed` in api/openapi.yaml.
export const watchRegionsSchema = z.object({
  default_region: regionSchema,
  items: z
    .array(z.object({ code: regionSchema, name: z.string().min(1).max(500) }))
    .max(250),
});

export type WatchRegions = z.output<typeof watchRegionsSchema>;

export const watchProvidersSchema = z.object({
  region: regionSchema,
  items: z.array(metadataCompanySchema).max(100),
});

export type WatchProvidersList = z.output<typeof watchProvidersSchema>;

export const metadataNamedSchema = z.object({
  id: discoverFilterIdSchema,
  name: z.string().min(1).max(500),
});

export type MetadataNamed = z.output<typeof metadataNamedSchema>;

// Filters known only by their identifier, with their API collections.
export const filterNameKindSchema = z.enum(["studios", "networks", "keywords"]);

export type FilterNameKind = z.output<typeof filterNameKindSchema>;
