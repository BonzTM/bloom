import { http, HttpResponse, type HttpResponseResolver } from "msw";
import {
  releaseQuerySchema,
  type Release,
  type ReleaseQuery,
  type ReleaseSearch,
  type SearchedSite,
} from "../features/indexers/api/release-schemas.js";
import { isMockBlocked } from "./download-handlers.js";
import { indexerRefusal, isMockIndexersOn } from "./indexer-handlers.js";

type ReleasesMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
}>;

export const MOCK_MAGNET =
  "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a";

export const MOCK_SEARCH_ID = "7d1f9a52-93f0-4a6e-9d4c-3f2a7f1c0009";

const CREATED = { created_at: "2027-01-02T12:00:00Z" };
const DAY_MS = 86_400_000;

let ends = "";

let sites: readonly SearchedSite[] = [];
let releases: readonly Release[] = [];
let query: ReleaseQuery | undefined;
let started: ReleaseQuery[] = [];

export function resetMockReleases(): void {
  sites = [];
  releases = [];
  query = undefined;
  started = [];
  ends = "";
}

export function mockSearchedSite(
  name: string,
  more: Partial<SearchedSite> = {},
): SearchedSite {
  const letter = name.charCodeAt(0).toString(16).padStart(4, "0");
  return {
    id: `0b6c1a52-93f0-4a6e-9d4c-3f2a7f1c${letter}`,
    name,
    state: "done",
    found: 0,
    skipped: {},
    ...more,
  };
}

export function mockRelease(
  number: number,
  more: Partial<Release> = {},
): Release {
  return {
    id: `${MOCK_SEARCH_ID}.${String(number)}`,
    site_name: "Alpha",
    protocol: "torznab",
    title: `Release ${String(number)}`,
    size: 1_500_000_000,
    published_at: "2027-01-01T12:00:00Z",
    seeders: 4,
    ...more,
  };
}

// What the next answers about the one search say.
export function setMockSearch(
  nextSites: readonly SearchedSite[],
  nextReleases: readonly Release[] = [],
  nextQuery?: ReleaseQuery,
): void {
  sites = nextSites;
  releases = nextReleases;
  query = nextQuery ?? query;
}

// When the results are gone. Without this, in a day.
export function setMockSearchEnd(at: string): void {
  ends = at;
}

export function mockSearchesStarted(): readonly ReleaseQuery[] {
  return started;
}

function search(): ReleaseSearch & typeof CREATED {
  return {
    ...CREATED,
    expires_at:
      ends === "" ? new Date(Date.now() + DAY_MS).toISOString() : ends,
    id: MOCK_SEARCH_ID,
    query: query ?? { kind: "text", text: "ubuntu" },
    finished: sites.every(({ state }) => state !== "searching"),
    found: releases.length,
    sites: [...sites],
  };
}

export function createReleaseHandlers({ jsonApi, denial }: ReleasesMock) {
  const path = "*/api/v1/indexers/searches";
  const refused = (id?: unknown): Response | undefined => {
    const no = denial();
    if (no?.status === 401) {
      return no;
    }
    if (!isMockIndexersOn()) {
      return indexerRefusal(404, "module_disabled");
    }
    return (
      no ??
      (id === undefined || id === MOCK_SEARCH_ID
        ? undefined
        : indexerRefusal(404, "not_found"))
    );
  };
  return [
    http.post(
      path,
      jsonApi(async ({ request }) => {
        const no = refused();
        if (no !== undefined) {
          return no;
        }
        query = releaseQuerySchema.parse(await request.json());
        started.push(query);
        return HttpResponse.json(search(), { status: 202 });
      }),
    ),
    http.get(
      `${path}/:id`,
      jsonApi(
        ({ params }) => refused(params.id) ?? HttpResponse.json(search()),
      ),
    ),
    http.get(
      `${path}/:id/results`,
      jsonApi(({ params, request }) => {
        const no = refused(params.id);
        if (no !== undefined) {
          return no;
        }
        const asked = new URL(request.url).searchParams;
        const from = Number(asked.get("cursor") ?? "0");
        const to = from + Number(asked.get("page_size") ?? "50");
        return HttpResponse.json({
          items: releases
            .slice(from, to)
            .map((one) =>
              isMockBlocked(one.title) ? { ...one, blocked: true } : one,
            ),
          next_cursor: to < releases.length ? String(to) : "",
        });
      }),
    ),
    http.post(
      "*/api/v1/indexers/releases/:id/file",
      jsonApi(({ params }) => {
        const no = refused();
        const release = releases.find(({ id }) => id === params.id);
        if (no !== undefined || release === undefined) {
          return no ?? indexerRefusal(404, "not_found");
        }
        return release.title.startsWith("Magnet")
          ? HttpResponse.json({ magnet: MOCK_MAGNET })
          : new HttpResponse("a file", {
              headers: {
                "Content-Type": "application/x-bittorrent",
                "Content-Disposition": `attachment; filename*=utf-8''${encodeURIComponent(release.title)}.torrent`,
              },
            });
      }),
    ),
  ];
}
