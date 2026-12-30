import {
  http,
  HttpResponse,
  type HttpResponseResolver,
  type JsonBodyType,
} from "msw";
import type {
  PeopleServer,
  Person,
} from "../features/people/api/people-schemas.js";

// What the shared mock server lends to a feature's own handlers.
export type MockKit = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => HttpResponse<JsonBodyType> | undefined;
  notFound: (message: string) => HttpResponse<JsonBodyType>;
  servers: () => readonly PeopleServer[];
}>;

const CABIN = "3d7f1a2b-0000-4000-8000-000000000001";
const LIVING_ROOM = "3d7f1a2b-0000-4000-8000-000000000002";

export const mockLibraryChoices = [
  { id: "f137a2dd21bbc1b99aa5c0f6bf02a805", name: "Movies" },
  { id: "a656b907eb3a73532e40e44b968d0225", name: "Shows" },
  { id: "7e64e319657a9516ec78490da03edccb", name: "Music" },
] as const;

function person(patch: Partial<Person> & Pick<Person, "id" | "name">): Person {
  return {
    administrator: false,
    disabled: false,
    library_access: { all: true, library_ids: [] },
    allow_downloads: true,
    allow_live_tv: true,
    max_active_sessions: 0,
    remote_bitrate_limit: 0,
    ...patch,
  };
}

export const PERSON_SAM = "5b1c2d3e-0000-4000-8000-000000000001";
export const PERSON_ROOT = "5b1c2d3e-0000-4000-8000-000000000002";
export const PERSON_ALICE = "5b1c2d3e-0000-4000-8000-000000000003";
export const PERSON_KIM = "5b1c2d3e-0000-4000-8000-000000000004";

const mockPeople: Readonly<Record<string, readonly Person[]>> = {
  [CABIN]: [
    person({
      id: PERSON_ALICE,
      name: "alice",
      last_seen_at: "2026-09-24T19:00:00Z",
      account: {
        id: "0b6c3d2e-1111-4a2b-9c3d-000000000002",
        username: "alice",
      },
    }),
    person({
      id: PERSON_ROOT,
      name: "root",
      administrator: true,
      last_seen_at: "2026-09-20T08:00:00Z",
    }),
    person({
      id: PERSON_SAM,
      name: "sam",
      last_seen_at: "2026-08-02T21:30:00Z",
      library_access: {
        all: false,
        library_ids: ["f137a2dd21bbc1b99aa5c0f6bf02a805"],
      },
      allow_downloads: false,
      max_active_sessions: 2,
      remote_bitrate_limit: 8_000_000,
    }),
  ],
  [LIVING_ROOM]: [person({ id: PERSON_KIM, name: "Kim", disabled: true })],
};

let people = new Map<string, readonly Person[]>();

export function resetMockPeople(): void {
  people = new Map(Object.entries(mockPeople));
}
resetMockPeople();

export function createPeopleHandlers(kit: MockKit) {
  return [
    http.get(
      "*/api/v1/people/servers",
      kit.jsonApi(
        () =>
          kit.denial() ??
          HttpResponse.json({ items: kit.servers(), next_cursor: "" }),
      ),
    ),
    http.get(
      "*/api/v1/people/servers/:serverId/libraries",
      kit.jsonApi(
        () => kit.denial() ?? HttpResponse.json({ items: mockLibraryChoices }),
      ),
    ),
    http.get(
      "*/api/v1/people/servers/:serverId/users",
      kit.jsonApi(({ params }) => {
        const denied = kit.denial();
        if (denied !== undefined) {
          return denied;
        }
        const serverId = String(params.serverId);
        if (!kit.servers().some((server) => server.id === serverId)) {
          return kit.notFound("media server not found");
        }
        return HttpResponse.json({
          items: people.get(serverId) ?? [],
          skipped: 0,
        });
      }),
    ),
  ];
}
