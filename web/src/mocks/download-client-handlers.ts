import { http, HttpResponse, type HttpResponseResolver } from "msw";
import { z } from "zod/v4";
import {
  downloadClientKindSchema,
  type DownloadClient,
} from "../features/download-clients/api/download-client-schemas.js";
import { indexerRefusal, mockDownloadersWork } from "./indexer-handlers.js";

type ClientsMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
}>;

export const mockClientCredential = " right password ";

export const mockDownloadClient: DownloadClient = {
  id: "0b6c1a52-93f0-4a6e-9d4c-3f2a7f1c0002",
  kind: "qbittorrent",
  name: "Alpha",
  address: "http://192.168.1.10:8080",
  username: "bloom",
  has_credential: true,
  category: "tv",
  login_refused: false,
  stalled_after_minutes: 60,
  revision: 1,
};

const CATEGORIES = ["*", "films", "tv"];

// What the server stores and answers. The pages do not read the times.
type StoredClient = DownloadClient &
  Readonly<{ created_at: string; updated_at: string }>;

const TIMES = {
  created_at: "2027-01-01T12:00:00Z",
  updated_at: "2027-01-01T12:00:00Z",
};

let clients: StoredClient[] = [];

export function resetMockDownloadClients(): void {
  clients = [];
}

export function setMockDownloadClients(next: readonly DownloadClient[]): void {
  clients = next.map((client) => ({ ...TIMES, ...client }));
}

const bodySchema = z.strictObject({
  kind: downloadClientKindSchema,
  name: z.string().min(1),
  address: z.url(),
  username: z.string(),
  credential: z.string().nullable().optional(),
  category: z.string(),
  stalled_after_minutes: z.number().int().min(15).max(10_080).optional(),
  revision: z.number().int().optional(),
});

const checkSchema = bodySchema.extend({ id: z.uuid().optional() });

const info = { version: "5.3.2", categories: CATEGORIES };

const checkFailed = (reason: string) =>
  indexerRefusal(422, "download_client_check_failed", { reason });

// Refuses as the server does, before anything is saved.
function refusal(body: z.output<typeof bodySchema>): Response | undefined {
  const entered = body.credential ?? "";
  if (entered !== "" && entered !== mockClientCredential) {
    return checkFailed("wrong_login");
  }
  return body.category === "" || CATEGORIES.includes(body.category)
    ? undefined
    : checkFailed("unknown_category");
}

async function save(
  request: Request,
  stored: StoredClient | undefined,
): Promise<Response> {
  const body = bodySchema.parse(await request.json());
  if (stored !== undefined && stored.revision !== body.revision) {
    return indexerRefusal(409, "download_client_changed");
  }
  const no = refusal(body);
  if (no !== undefined) {
    return no;
  }
  const { credential, ...settings } = body;
  const client: StoredClient = {
    ...TIMES,
    ...settings,
    id: stored?.id ?? crypto.randomUUID(),
    has_credential:
      credential === undefined || credential === ""
        ? (stored?.has_credential ?? false)
        : credential !== null,
    login_refused: false,
    stalled_after_minutes:
      settings.stalled_after_minutes ?? stored?.stalled_after_minutes ?? 60,
    revision: (stored?.revision ?? 0) + 1,
  };
  clients = [...clients.filter(({ id }) => id !== client.id), client].sort(
    (a, b) => a.name.localeCompare(b.name),
  );
  return HttpResponse.json(client, {
    status: stored === undefined ? 201 : 200,
  });
}

export function createDownloadClientHandlers({ jsonApi, denial }: ClientsMock) {
  // As the server: first the session, then the module, and then the permission.
  const refused = (): Response | undefined => {
    const no = denial();
    return no?.status === 401 || mockDownloadersWork()
      ? no
      : indexerRefusal(404, "module_disabled");
  };
  const find = (id: unknown) => clients.find((client) => client.id === id);
  const missing = () => indexerRefusal(404, "not_found");
  const path = "*/api/v1/downloaders/clients";
  return [
    http.get(
      path,
      jsonApi(
        () =>
          refused() ?? HttpResponse.json({ items: clients, next_cursor: "" }),
      ),
    ),
    http.post(
      path,
      jsonApi(({ request }) => refused() ?? save(request, undefined)),
    ),
    http.post(
      `${path}/check`,
      jsonApi(
        async ({ request }) =>
          refused() ??
          refusal(checkSchema.parse(await request.json())) ??
          HttpResponse.json(info),
      ),
    ),
    http.put(
      `${path}/:id`,
      jsonApi(({ request, params }) => {
        const stored = find(params.id);
        return (
          refused() ??
          (stored === undefined ? missing() : save(request, stored))
        );
      }),
    ),
    http.post(
      `${path}/:id/test`,
      jsonApi(({ params }) => {
        const client = find(params.id);
        const no = refused() ?? (client === undefined ? missing() : undefined);
        if (no !== undefined) {
          return no;
        }
        if (
          client?.category !== "" &&
          !CATEGORIES.includes(client?.category ?? "")
        ) {
          return checkFailed("unknown_category");
        }
        clients = clients.map((client) =>
          client.id === params.id
            ? { ...client, login_refused: false }
            : client,
        );
        return HttpResponse.json(info);
      }),
    ),
    http.delete(
      `${path}/:id`,
      jsonApi(({ params }) => {
        const no =
          refused() ?? (find(params.id) === undefined ? missing() : undefined);
        if (no !== undefined) {
          return no;
        }
        clients = clients.filter(({ id }) => id !== params.id);
        return new HttpResponse(null, { status: 204 });
      }),
    ),
  ];
}
