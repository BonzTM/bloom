import { http, HttpResponse, type HttpResponseResolver } from "msw";
import type {
  MetadataDiscoverTitle,
  MetadataTitle,
} from "../features/requests/api/metadata-schemas.js";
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
  titleStates: (
    kind: "movie" | "series",
    providerId: string,
  ) => Pick<MetadataDiscoverTitle, "request_state" | "availability">;
}>;

// A keyword no title carries, for the empty state.
export const EMPTY_KEYWORD_ID = 404;

export const MISSING_PERSON_ID = 404;

const PAGE_SIZE = 20;
const TOTAL_PAGES = 3;

const FILTER_NAMES: Readonly<Record<string, Readonly<Record<string, string>>>> =
  {
    studios: { "923": "Legendary Pictures" },
    networks: { "49": "HBO" },
    keywords: {
      "1826": "desert",
      "818": "based on novel or book",
      "404": "nothing at all",
    },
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
  titleStates: DiscoveryMockDependencies["titleStates"],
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
      ...titleStates(kind, providerId),
    };
  });
}

const LONG_BIOGRAPHY = Array.from(
  { length: 4 },
  (_, index) =>
    `Paragraph ${String(index + 1)}. An actor whose work spans quiet dramas and large adventures, known for careful preparation and for returning to the same directors over the years.`,
).join("\n\n");

// A credit as a poster row's title, without what only a credit carries.
function plainTitle(credit: object): object {
  const extras = ["characters", "jobs", "release_date", "popularity"];
  return Object.fromEntries(
    Object.entries(credit).filter(([name]) => !extras.includes(name)),
  );
}

// Any person: the well-known one has a long biography and a filmography in
// both roles; the others have neither photo, facts, nor titles.
function mockPerson(
  id: number,
  titleStates: DiscoveryMockDependencies["titleStates"],
) {
  if (id !== 1) {
    return {
      id,
      name: "Unpictured Actor",
      biography: "",
      known_for_department: "",
      birthplace: "",
      profile_path: "",
      imdb_id: "",
      known_for: [],
      credits: [],
    };
  }
  const credit = (
    kind: "movie" | "series",
    providerId: string,
    title: string,
    year: number,
    popularity: number,
    characters: readonly string[],
    jobs: readonly string[] = [],
  ) => ({
    kind,
    provider: "tmdb",
    provider_id: providerId,
    title,
    year,
    overview: "",
    poster_path: `/person-${providerId}.jpg`,
    backdrop_path: "",
    ...titleStates(kind, providerId),
    characters,
    jobs,
    ...(year === 0 ? {} : { release_date: `${String(year)}-06-01T00:00:00Z` }),
    popularity,
  });
  const credits = [
    credit(
      "movie",
      "693134",
      "Dune: Part Two",
      2024,
      80,
      ["Paul"],
      ["Producer"],
    ),
    credit("movie", "438631", "Dune", 2021, 95, ["Paul"]),
    credit("series", "1396", "The Arrival", 2021, 20, ["Stranger"]),
    credit("movie", "9901", "Untitled Project", 0, 1, []),
  ];
  return {
    id,
    name: "Timothée Chalamet",
    biography: LONG_BIOGRAPHY,
    known_for_department: "Acting",
    birthplace: "New York City, New York, USA",
    profile_path: "/chalamet.jpg",
    imdb_id: "nm3154303",
    birthday: "1995-12-27T00:00:00Z",
    known_for: credits.slice(0, 2).map(plainTitle),
    credits,
  };
}

export const mockCollectionRef = {
  id: 726871,
  name: "Dune Collection",
  poster_path: "/dune-collection.jpg",
  backdrop_path: "/dune-backdrop.jpg",
};

// Three films the mock catalogue can request, one of which always meets the
// quota, and one already in the library.
function mockCollection(titleStates: DiscoveryMockDependencies["titleStates"]) {
  const film = (providerId: string, title: string, year: number) => ({
    kind: "movie",
    provider: "tmdb",
    provider_id: providerId,
    title,
    year,
    overview: "",
    poster_path: `/collection-${providerId}.jpg`,
    backdrop_path: "",
    ...titleStates("movie", providerId),
    release_date: `${String(year)}-01-01T00:00:00Z`,
  });
  return {
    ...mockCollectionRef,
    overview: "Noble houses fight over a desert planet and what it holds.",
    parts: [
      film("949", "Heat", 1995),
      film("550", "Fight Club", 1999),
      film("27205", "Inception", 2010),
      film("438631", "Dune", 2021),
    ],
  };
}

const MOCK_PEOPLE = [
  {
    id: 1,
    name: "Timothée Chalamet",
    known_for_department: "Acting",
    profile_path: "/chalamet.jpg",
    known_for: ["Dune", "Wonka"],
  },
  {
    id: 2,
    name: "Unpictured Actor",
    known_for_department: "Acting",
    profile_path: "",
    known_for: [],
  },
];

// Matching titles and people. "film" finds two pages of numbered films.
export function mockSearch(
  needle: string,
  kind: string | null,
  cursor: string | null,
  catalogue: readonly MetadataTitle[],
  titleStates: DiscoveryMockDependencies["titleStates"],
) {
  const page = Number(cursor ?? "1");
  if (needle === "film" && kind !== "person") {
    const filter = readBrowseFilter("movie", new URLSearchParams());
    return {
      items: browseItems("movie", filter, page, titleStates),
      people: [],
      next_cursor: page >= 2 ? "" : String(page + 1),
    };
  }
  return {
    items: catalogue
      .filter(
        (title) =>
          title.title.toLowerCase().includes(needle) &&
          (kind === null || title.kind === kind),
      )
      .map((title) => ({
        ...title,
        ...titleStates(title.kind, title.provider_id),
      })),
    people: MOCK_PEOPLE.filter(
      (person) =>
        (kind === null || kind === "person") &&
        person.name.toLowerCase().includes(needle),
    ),
    next_cursor: "",
  };
}

export function createDiscoveryHandlers({
  jsonApi,
  envelope,
  denial,
  titleStates,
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
      const items = browseItems(kind, filter, page, titleStates);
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
    http.get(
      "*/api/v1/metadata/people/:id",
      jsonApi(({ params }) => {
        const id = Number(params.id);
        return (
          denial() ??
          (id === MISSING_PERSON_ID
            ? envelope(404, "not_found", "unknown person")
            : HttpResponse.json(mockPerson(id, titleStates)))
        );
      }),
    ),
    http.get(
      "*/api/v1/metadata/collections/:id",
      jsonApi(
        ({ params }) =>
          denial() ??
          (Number(params.id) === mockCollectionRef.id
            ? HttpResponse.json(mockCollection(titleStates))
            : envelope(404, "not_found", "unknown collection")),
      ),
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
