import { http, HttpResponse, type HttpResponseResolver } from "msw";
import {
  readBrowseFilter,
  type BrowseFilter,
} from "../features/requests/api/browse-schemas.js";

// What the discovery mocks share with the rest of the mock server.
export type DiscoveryMockDependencies = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  envelope: (
    status: number,
    code: "not_found" | "validation_failed",
    message: string,
  ) => Response;
  denial: () => Response | undefined;
  requestState: (kind: "movie" | "series", providerId: string) => string;
}>;

// A keyword no title carries, for the empty state.
export const EMPTY_KEYWORD_ID = 404;

const PAGE_SIZE = 20;
const TOTAL_PAGES = 3;

const FILTER_NAMES: Readonly<Record<string, Readonly<Record<string, string>>>> =
  {
    studios: { "923": "Legendary Pictures" },
    networks: { "49": "HBO" },
    keywords: { "818": "based on novel or book", "404": "nothing at all" },
  };

const WATCH_PROVIDERS = [
  { id: 8, name: "Netflix", logo_path: "/netflix.jpg" },
  { id: 337, name: "Disney Plus", logo_path: "/disney.jpg" },
  { id: 1899, name: "Max", logo_path: "" },
];

// Titles named after the filter's sort, numbered through every page. The
// last title of a page returns as the first of the next, the way TMDB's
// shifting order repeats one.
function browseItems(
  kind: "movie" | "series",
  filter: BrowseFilter,
  page: number,
  requestState: DiscoveryMockDependencies["requestState"],
) {
  if (filter.keyword === EMPTY_KEYWORD_ID) {
    return [];
  }
  const first = (page - 1) * (PAGE_SIZE - 1);
  return Array.from({ length: PAGE_SIZE }, (_, index) => {
    const ordinal = first + index + 1;
    const providerId = String((kind === "movie" ? 7000 : 8000) + ordinal);
    return {
      kind,
      provider: "tmdb",
      provider_id: providerId,
      title: `${kind === "movie" ? "Film" : "Show"} ${String(ordinal)}`,
      year: filter.yearFrom ?? 2024,
      overview: "",
      poster_path: ordinal % 5 === 0 ? "" : `/browse-${String(ordinal)}.jpg`,
      backdrop_path: "",
      request_state: requestState(kind, providerId),
    };
  });
}

export function createDiscoveryHandlers({
  jsonApi,
  envelope,
  denial,
  requestState,
}: DiscoveryMockDependencies) {
  const browse = (kind: "movie" | "series") =>
    jsonApi(({ request }) => {
      const params = new URL(request.url).searchParams;
      const cursor = params.get("cursor") ?? "1";
      if (!/^[1-9][0-9]{0,2}$/.test(cursor)) {
        return envelope(422, "validation_failed", "invalid cursor");
      }
      const page = Number(cursor);
      const filter = readBrowseFilter(kind, params);
      const items = browseItems(kind, filter, page, requestState);
      return (
        denial() ??
        HttpResponse.json({
          items,
          next_cursor:
            items.length === 0 || page >= TOTAL_PAGES ? "" : String(page + 1),
        })
      );
    });
  return [
    http.get("*/api/v1/metadata/discover/movies", browse("movie")),
    http.get("*/api/v1/metadata/discover/series", browse("series")),
    http.get(
      "*/api/v1/metadata/watch-regions",
      jsonApi(
        () =>
          denial() ??
          HttpResponse.json({
            default_region: "US",
            items: [
              { code: "DE", name: "Germany" },
              { code: "US", name: "United States of America" },
            ],
          }),
      ),
    ),
    http.get(
      "*/api/v1/metadata/watch-providers",
      jsonApi(({ request }) => {
        const params = new URL(request.url).searchParams;
        const region = params.get("region") ?? "US";
        return (
          denial() ??
          HttpResponse.json({
            region,
            items:
              region === "US" ? WATCH_PROVIDERS : WATCH_PROVIDERS.slice(0, 1),
          })
        );
      }),
    ),
    ...Object.entries(FILTER_NAMES).map(([collection, names]) =>
      http.get(
        `*/api/v1/metadata/${collection}/:id`,
        jsonApi(({ params }) => {
          const id = String(params.id);
          const name = names[id];
          return (
            denial() ??
            (name === undefined
              ? envelope(404, "not_found", "unknown identifier")
              : HttpResponse.json({ id: Number(id), name }))
          );
        }),
      ),
    ),
  ];
}
