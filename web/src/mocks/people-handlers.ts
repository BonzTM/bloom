import {
  http,
  HttpResponse,
  type HttpResponseResolver,
  type JsonBodyType,
  type PathParams,
} from "msw";
import {
  personChangeSchema,
  personExpiryRequestSchema,
  personSchema,
  type PeopleServer,
  type Person,
} from "../features/people/api/people-schemas.js";

// What the shared mock server lends to a feature's own handlers.
export type MockKit = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => HttpResponse<JsonBodyType> | undefined;
  notFound: (message: string) => HttpResponse<JsonBodyType>;
  // Answers 409 when the person is a media-server administrator.
  administrator: () => HttpResponse<JsonBodyType>;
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
  [LIVING_ROOM]: [
    person({
      id: PERSON_KIM,
      name: "Kim",
      disabled: true,
      expiry: {
        expires_at: new Date(2026, 8, 1, 23, 59, 59).toISOString(),
        action: "disable",
        state: "applied",
      },
    }),
  ],
};

export const VALID_RESET_CODE = "RESETRESETRESETRESETRESETA";
let resetUsed = false;

let people = new Map<string, readonly Person[]>();

export function resetMockPeople(): void {
  people = new Map(Object.entries(mockPeople));
  resetUsed = false;
}
resetMockPeople();

const PERSON = "*/api/v1/people/servers/:serverId/users/:personId";

// Applies one change, or removes the person when it answers undefined.
function changePerson(
  kit: MockKit,
  params: PathParams,
  apply: (found: Person) => Person | undefined,
) {
  const denied = kit.denial();
  if (denied !== undefined) {
    return denied;
  }
  const serverId = String(params.serverId);
  const all = people.get(serverId) ?? [];
  const found = all.find((item) => item.id === params.personId);
  if (found === undefined) {
    return kit.notFound("media user not found");
  }
  if (found.administrator) {
    return kit.administrator();
  }
  people.set(
    serverId,
    all.flatMap((item) => (item === found ? (apply(item) ?? []) : [item])),
  );
  return new HttpResponse(null, { status: 204 });
}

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
    http.patch(
      PERSON,
      kit.jsonApi(async ({ params, request }) => {
        const change = personChangeSchema.parse(await request.json());
        return changePerson(kit, params, (found) =>
          personSchema.parse({ ...found, ...change }),
        );
      }),
    ),
    http.put(
      `${PERSON}/expiry`,
      kit.jsonApi(async ({ params, request }) => {
        const expiry = personExpiryRequestSchema.parse(await request.json());
        return changePerson(kit, params, (found) => ({
          ...found,
          expiry: { ...expiry, state: "scheduled" },
        }));
      }),
    ),
    http.post(
      `${PERSON}/password-reset`,
      kit.jsonApi(({ params }) => {
        const answer = changePerson(kit, params, (found) => found);
        return answer.ok
          ? HttpResponse.json(
              {
                reset_path: `/reset/${VALID_RESET_CODE}`,
                expires_at: "2026-09-25T12:00:00Z",
              },
              { status: 201 },
            )
          : answer;
      }),
    ),
    http.get(
      "*/api/v1/password-reset/:code",
      kit.jsonApi(({ params }) =>
        params.code === VALID_RESET_CODE && !resetUsed
          ? HttpResponse.json({
              media_server_name: "Cabin",
              media_server_url: "https://watch.example",
              username: "sam",
              password_rule:
                "15 to 1024 characters. Common passwords are refused.",
            })
          : kit.notFound("password reset link not found"),
      ),
    ),
    http.post(
      "*/api/v1/password-reset/:code",
      kit.jsonApi(({ params }) => {
        if (params.code !== VALID_RESET_CODE || resetUsed) {
          return kit.notFound("password reset link not found");
        }
        resetUsed = true;
        return new HttpResponse(null, { status: 204 });
      }),
    ),
    http.delete(
      `${PERSON}/expiry`,
      kit.jsonApi(({ params }) =>
        changePerson(kit, params, (found) => {
          const next = { ...found };
          delete next.expiry;
          return next;
        }),
      ),
    ),
    http.delete(
      PERSON,
      kit.jsonApi(({ params }) => changePerson(kit, params, () => undefined)),
    ),
  ];
}
