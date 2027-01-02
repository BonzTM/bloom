import { http, HttpResponse, type HttpResponseResolver } from "msw";
import { z } from "zod/v4";
import {
  indexerProtocolSchema,
  type IndexerSite,
} from "../features/indexers/api/indexer-schemas.js";
import type { Module } from "../features/modules/api/modules-api.js";

type IndexersMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
}>;

export const mockIndexerKey = "right-key";

// What the server stores and answers. The pages do not read the times.
type StoredSite = IndexerSite &
  Readonly<{ created_at: string; updated_at: string }>;

const TIMES = {
  created_at: "2027-01-01T12:00:00Z",
  updated_at: "2027-01-01T12:00:00Z",
};

export const mockIndexerSite: IndexerSite = {
  id: "0b6c1a52-93f0-4a6e-9d4c-3f2a7f1c0001",
  protocol: "newznab",
  name: "Alpha",
  address: "https://alpha.example.com/api",
  has_api_key: true,
  allowed_hosts: ["files.example.com"],
  searches_per_day: 100,
  media_kinds: ["movies", "series"],
  enabled: true,
  revision: 1,
};

const OFF: Module = { name: "indexers", enabled: false, status: "off" };
const DOWNLOADERS_OFF: Module = { ...OFF, name: "downloaders" };

let module = OFF;
let downloaders = DOWNLOADERS_OFF;
let sites: StoredSite[] = [];

export function resetMockIndexers(): void {
  module = OFF;
  downloaders = DOWNLOADERS_OFF;
  sites = [];
}

export function setMockModule(status: Module["status"]): void {
  module = {
    ...OFF,
    status,
    enabled: status === "on" || status === "starting",
  };
}

// Downloaders is on. `missing` is what an older version turned off.
export function setMockDownloaders(missing: readonly string[] = []): void {
  setMockModule(missing.length === 0 ? "on" : "off");
  downloaders = {
    ...DOWNLOADERS_OFF,
    enabled: true,
    status: missing.length === 0 ? "on" : "off",
    ...(missing.length === 0 ? {} : { missing: [...missing] }),
  };
}

export function mockDownloadersWork(): boolean {
  return downloaders.enabled && module.enabled;
}

export function setMockIndexerSites(next: readonly IndexerSite[]): void {
  setMockModule("on");
  sites = next.map((site) => ({ ...TIMES, ...site }));
}

export function indexerRefusal(
  status: number,
  code: string,
  more: object = {},
): Response {
  return HttpResponse.json({ code, message: "refused", ...more }, { status });
}

const bodySchema = z.strictObject({
  protocol: indexerProtocolSchema,
  name: z.string().min(1),
  address: z.url(),
  api_key: z.string().nullable().optional(),
  allowed_hosts: z.array(z.string()),
  searches_per_day: z.number().int().nullable(),
  fetches_per_day: z.number().int().nullable(),
  revision: z.number().int().optional(),
});

// Saves as the server does: only after the key was right.
async function save(
  request: Request,
  stored: StoredSite | undefined,
): Promise<Response> {
  const body = bodySchema.parse(await request.json());
  const key = body.api_key;
  if (typeof key === "string" && key !== "" && key !== mockIndexerKey) {
    return indexerRefusal(422, "indexer_check_failed", {
      reason: "unauthorized",
    });
  }
  if (stored !== undefined && stored.revision !== body.revision) {
    return indexerRefusal(409, "indexer_site_changed");
  }
  const site: StoredSite = {
    ...TIMES,
    id: stored?.id ?? crypto.randomUUID(),
    protocol: body.protocol,
    name: body.name,
    address: body.address,
    has_api_key:
      key === undefined || key === ""
        ? (stored?.has_api_key ?? false)
        : key !== null,
    allowed_hosts: body.allowed_hosts,
    media_kinds: ["movies"],
    enabled: stored?.enabled ?? true,
    revision: (stored?.revision ?? 0) + 1,
    ...(body.searches_per_day === null
      ? {}
      : { searches_per_day: body.searches_per_day }),
    ...(body.fetches_per_day === null
      ? {}
      : { fetches_per_day: body.fetches_per_day }),
  };
  sites = [...sites.filter(({ id }) => id !== site.id), site].sort((a, b) =>
    a.name.localeCompare(b.name),
  );
  return HttpResponse.json(site, { status: stored === undefined ? 201 : 200 });
}

export function createIndexerHandlers({ jsonApi, denial }: IndexersMock) {
  // As the server: first the session, then the module, and then the permission.
  const refused = (): Response | undefined => {
    const no = denial();
    return no?.status === 401 || module.enabled
      ? no
      : indexerRefusal(404, "module_disabled");
  };
  const find = (id: unknown) => sites.find((site) => site.id === id);
  const missing = () => indexerRefusal(404, "not_found");
  const path = "*/api/v1/indexers/sites";
  return [
    http.get(
      "*/api/v1/modules",
      jsonApi(
        () => denial() ?? HttpResponse.json({ items: [module, downloaders] }),
      ),
    ),
    http.put(
      "*/api/v1/modules/:name",
      jsonApi(async ({ request, params }) => {
        const no = denial();
        if (no !== undefined) {
          return no;
        }
        const { enabled } = z
          .object({ enabled: z.boolean() })
          .parse(await request.json());
        if (params.name === "indexers") {
          if (!enabled && downloaders.enabled) {
            return indexerRefusal(409, "module_in_use", {
              modules: ["downloaders"],
            });
          }
          setMockModule(enabled ? "on" : "off");
          if (enabled && downloaders.enabled) {
            setMockDownloaders();
          }
          return HttpResponse.json(module);
        }
        if (enabled && !module.enabled) {
          return indexerRefusal(409, "module_missing", {
            modules: ["indexers"],
          });
        }
        downloaders = {
          ...DOWNLOADERS_OFF,
          enabled,
          status: enabled ? "on" : "off",
        };
        return HttpResponse.json(downloaders);
      }),
    ),
    http.get(
      path,
      jsonApi(
        () => refused() ?? HttpResponse.json({ items: sites, next_cursor: "" }),
      ),
    ),
    http.post(
      path,
      jsonApi(({ request }) => refused() ?? save(request, undefined)),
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
    http.put(
      `${path}/:id/enabled`,
      jsonApi(async ({ request, params }) => {
        const stored = find(params.id);
        const no = refused() ?? (stored === undefined ? missing() : undefined);
        if (stored === undefined || no !== undefined) {
          return no;
        }
        const { enabled } = z
          .object({ enabled: z.boolean() })
          .parse(await request.json());
        const site = { ...stored, enabled };
        sites = sites.map((one) => (one.id === site.id ? site : one));
        return HttpResponse.json(site);
      }),
    ),
    http.post(
      `${path}/:id/test`,
      jsonApi(({ params }) => {
        const stored = find(params.id);
        const no = refused() ?? (stored === undefined ? missing() : undefined);
        if (stored === undefined || no !== undefined) {
          return no;
        }
        if (!stored.enabled) {
          return indexerRefusal(409, "indexer_site_off");
        }
        const works = { ...stored };
        delete works.failure;
        sites = sites.map((one) => (one.id === works.id ? works : one));
        return HttpResponse.json(works);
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
        sites = sites.filter(({ id }) => id !== params.id);
        return new HttpResponse(null, { status: 204 });
      }),
    ),
  ];
}
