import { http, HttpResponse, type HttpResponseResolver } from "msw";
import { z } from "zod/v4";
import {
  indexerProtocolSchema,
  type AvailableSite,
  type DefinitionState,
  type Helper,
  type SiteFormFields,
  type IndexerSite,
} from "../features/indexers/api/indexer-schemas.js";
import type { Module } from "../features/modules/api/modules-api.js";

type IndexersMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
  // For the list of the modules, which more people may read.
  listDenial: () => Response | undefined;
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

export const mockDefinitions: DefinitionState = {
  source: {
    address: "https://source.example.com/definitions.zip",
    allowed_hosts: ["files.example.com"],
    is_default: true,
  },
  loading: false,
  looking: false,
  set: {
    uploaded: false,
    is_default: true,
    address: "https://source.example.com/definitions.zip",
    version: "ed76c8a",
    published_at: "2026-12-30T08:00:00Z",
    added_at: "2027-01-01T12:00:00Z",
    definitions: 578,
    unreadable: 1,
    problems: [{ site_id: "oldsite", problem: "the filter x is not known" }],
  },
};

export const mockTrackerKey = "right-tracker-key";

export const mockTrackerForm: SiteFormFields = {
  id: "tracker",
  name: "Tracker",
  definition_checksum: "checksum-1",
  type: "private",
  language: "en-US",
  media_kinds: ["movies"],
  addresses: ["https://tracker.example.com/", "https://old.example.com/"],
  takes_helper: true,
  settings: [
    { name: "apikey", type: "text", label: "API key", secret: true },
    {
      name: "help",
      type: "info",
      label: "Where to find it",
      secret: false,
      note: [
        { text: "1. Open your profile\n2. See " },
        {
          text: "the help",
          url: "https://help.example.org/a",
          host: "help.example.org",
        },
      ],
    },
    { name: "free", type: "checkbox", label: "Only free", secret: false },
    {
      name: "sort",
      type: "select",
      label: "Sort",
      secret: false,
      default: "new",
      options: [
        { value: "new", label: "Newest" },
        { value: "big", label: "Largest" },
      ],
    },
    { name: "user", type: "text", label: "User", secret: false },
  ],
};

// The site has moved in the newer definition.
export const mockNewerForm: SiteFormFields = {
  ...mockTrackerForm,
  definition_checksum: "checksum-2",
  addresses: ["https://moved.example.com/"],
};

// As many as the public set has.
export const mockAvailableSites: readonly AvailableSite[] = [
  mockTrackerForm,
  {
    id: "pages",
    name: "Pages",
    type: "public",
    language: "de-DE",
    media_kinds: [],
    problem: "Bloom cannot show the picture yet that a person has to read",
  },
  ...Array.from({ length: 600 }, (_, index) => ({
    id: `site${String(index)}`,
    name: `Site ${String(index)}`,
    type: index % 2 === 0 ? "public" : "private",
    language: "fr-FR",
    media_kinds: ["series"],
  })),
];

let module = OFF;
let downloaders = DOWNLOADERS_OFF;
let sites: StoredSite[] = [];
let definitions = mockDefinitions;
let helper: Helper | undefined;

export const mockHelper: Helper = {
  id: "0b6c1a52-93f0-4a6e-9d4c-3f2a7f1c00aa",
  address: "http://helper.example.com:8191",
  changed_at: "2027-01-01T12:00:00Z",
};

export function setMockHelper(next: Helper | undefined): void {
  helper = next;
}

// The helper is one of the connections while there is one.
export function mockHelperConnections() {
  return helper === undefined || !module.enabled
    ? []
    : [{ kind: "indexer_helper", id: helper.id, name: "Bot-check helper" }];
}

export function setMockDefinitions(next: DefinitionState): void {
  definitions = next;
}

export function isMockIndexersOn(): boolean {
  return module.enabled;
}

export function resetMockIndexers(): void {
  module = OFF;
  downloaders = DOWNLOADERS_OFF;
  sites = [];
  definitions = mockDefinitions;
  helper = undefined;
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

const sourceSchema = z.strictObject({
  address: z.url().nullable(),
  allowed_hosts: z.array(z.string()),
});

// Saves the source as the server does: the set in use stays until the new one is there.
async function saveSource(request: Request): Promise<Response> {
  const { address, allowed_hosts } = sourceSchema.parse(await request.json());
  if (address !== null && new URL(address).search !== "") {
    return indexerRefusal(422, "validation_failed", {
      fields: [{ field: "address", code: "invalid", message: "no query" }],
    });
  }
  const { set } = definitions;
  definitions = {
    source:
      address === null
        ? mockDefinitions.source
        : { address, allowed_hosts, is_default: false },
    loading: true,
    ...(set === undefined ? {} : { set }),
  };
  return HttpResponse.json(definitions);
}

async function useBefore(request: Request): Promise<Response> {
  const { id } = z.strictObject({ id: z.uuid() }).parse(await request.json());
  const { before, set } = definitions;
  if (before?.id !== id || set === undefined) {
    return indexerRefusal(409, "definition_set_changed");
  }
  definitions = {
    source: definitions.source,
    loading: false,
    set: {
      ...set,
      uploaded: before.uploaded,
      version: before.version,
      added_at: before.added_at,
    },
    before: {
      ...before,
      id: crypto.randomUUID(),
      uploaded: set.uploaded,
      version: set.version,
      added_at: set.added_at,
    },
  };
  return HttpResponse.json(definitions);
}

function retry(): Response {
  definitions = {
    ...definitions,
    failure: undefined,
    looking: !definitions.loading,
  };
  return HttpResponse.json(definitions);
}

// The mock takes the text of the file as the one definition in it.
async function upload(request: Request): Promise<Response> {
  if (request.headers.get("content-type") !== "application/zip") {
    return indexerRefusal(415, "unsupported_media_type");
  }
  if ((await request.text()) !== "one definition") {
    return indexerRefusal(422, "validation_failed", {
      fields: [
        {
          field: "file",
          code: "invalid",
          message: "the archive has no definition that Bloom can use",
        },
      ],
    });
  }
  definitions = {
    source: definitions.source,
    loading: false,
    set: {
      uploaded: true,
      is_default: false,
      version: "0123456789ab",
      license: "MIT License",
      added_at: "2027-01-01T13:00:00Z",
      definitions: 1,
      unreadable: 0,
      problems: [],
    },
  };
  return HttpResponse.json(definitions);
}

// Only the address of the helper passes, as at the server.
async function saveHelper(request: Request): Promise<Response> {
  const { address } = z
    .strictObject({ address: z.url() })
    .parse(await request.json());
  if (new URL(address).hostname === "localhost") {
    return indexerRefusal(422, "validation_failed", {
      fields: [
        {
          field: "address",
          code: "forbidden_address",
          message: "leads to the machine of Bloom itself",
        },
      ],
    });
  }
  if (address !== mockHelper.address) {
    return indexerRefusal(422, "indexer_helper_check_failed", {
      reason: "not_a_helper",
    });
  }
  helper = mockHelper;
  return HttpResponse.json({ helper, version: "3.5.2" });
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

const trackerSchema = z.strictObject({
  definition_id: z.literal("tracker"),
  definition_checksum: z.string(),
  name: z.string().min(1),
  address: z.url(),
  settings: z.record(z.string(), z.string().nullable()),
  use_helper: z.boolean(),
  allowed_hosts: z.array(z.string()),
  searches_per_day: z.number().int().nullable(),
  fetches_per_day: z.number().int().nullable(),
  revision: z.number().int().optional(),
});

// A site of the list. Its secret is only in the names of what is stored.
function saveTracker(
  body: z.output<typeof trackerSchema>,
  stored: StoredSite | undefined,
): Response {
  const isNewer =
    stored !== undefined &&
    body.definition_checksum === mockNewerForm.definition_checksum;
  if (
    !isNewer &&
    body.definition_checksum !== mockTrackerForm.definition_checksum
  ) {
    return indexerRefusal(409, "indexer_definition_changed");
  }
  const { apikey, ...readable } = body.settings;
  if (typeof apikey === "string" && apikey !== mockTrackerKey) {
    return indexerRefusal(422, "indexer_check_failed", {
      reason: "unauthorized",
    });
  }
  const settings = { ...stored?.definition?.settings };
  for (const [name, value] of Object.entries(readable)) {
    if (value !== null) {
      settings[name] = value;
    }
  }
  const hasKey =
    apikey === undefined ? (stored?.has_api_key ?? false) : apikey !== null;
  const site: StoredSite = {
    ...TIMES,
    id: stored?.id ?? crypto.randomUUID(),
    protocol: "torznab",
    name: body.name,
    address: body.address,
    has_api_key: hasKey,
    allowed_hosts: body.allowed_hosts,
    media_kinds: ["movies"],
    enabled: stored?.enabled ?? true,
    revision: (stored?.revision ?? 0) + 1,
    definition: {
      id: "tracker",
      settings,
      stored_settings: hasKey ? ["apikey"] : [],
      uses_helper: body.use_helper,
    },
  };
  sites = [...sites.filter(({ id }) => id !== site.id), site];
  return HttpResponse.json(site, { status: stored === undefined ? 201 : 200 });
}

// Saves as the server does: only after the key was right.
async function save(
  request: Request,
  stored: StoredSite | undefined,
): Promise<Response> {
  const sent: unknown = await request.json();
  const tracker = trackerSchema.safeParse(sent);
  if (tracker.success) {
    return saveTracker(tracker.data, stored);
  }
  const body = bodySchema.parse(sent);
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

export function createIndexerHandlers({
  jsonApi,
  denial,
  listDenial,
}: IndexersMock) {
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
  const definitionsPath = "*/api/v1/indexers/definitions";
  const helperPath = "*/api/v1/indexers/helper";
  return [
    http.get(
      helperPath,
      jsonApi(
        () =>
          refused() ??
          HttpResponse.json(helper === undefined ? {} : { helper }),
      ),
    ),
    http.put(
      helperPath,
      jsonApi(({ request }) => refused() ?? saveHelper(request)),
    ),
    http.delete(
      helperPath,
      jsonApi(() => {
        const no = refused();
        if (no === undefined) {
          helper = undefined;
        }
        return no ?? new HttpResponse(null, { status: 204 });
      }),
    ),
    http.get(
      definitionsPath,
      jsonApi(() => refused() ?? HttpResponse.json(definitions)),
    ),
    http.get(
      `${definitionsPath}/sites`,
      jsonApi(
        () => refused() ?? HttpResponse.json({ items: mockAvailableSites }),
      ),
    ),
    http.get(
      `${definitionsPath}/sites/:id`,
      jsonApi(
        ({ params }) =>
          refused() ??
          (params.id === "tracker"
            ? HttpResponse.json(mockTrackerForm)
            : missing()),
      ),
    ),
    http.get(
      `${path}/:id/form`,
      jsonApi(
        ({ params, request }) =>
          refused() ??
          (find(params.id)?.definition === undefined
            ? missing()
            : HttpResponse.json(
                new URL(request.url).searchParams.get("version") === "newer"
                  ? mockNewerForm
                  : mockTrackerForm,
              )),
      ),
    ),
    http.post(
      `${path}/:id/definition/retry`,
      jsonApi(({ params }) => {
        const stored = find(params.id);
        const no = refused() ?? (stored === undefined ? missing() : undefined);
        if (stored?.definition?.update === undefined || no !== undefined) {
          return no ?? missing();
        }
        const { version } = stored.definition.update;
        const site = {
          ...stored,
          definition: {
            ...stored.definition,
            update: { state: "waiting", version },
          },
        };
        sites = sites.map((one) => (one.id === site.id ? site : one));
        return HttpResponse.json(site);
      }),
    ),
    http.put(
      `${definitionsPath}/source`,
      jsonApi(({ request }) => refused() ?? saveSource(request)),
    ),
    http.post(
      `${definitionsPath}/retry`,
      jsonApi(() => refused() ?? retry()),
    ),
    http.post(
      `${definitionsPath}/before`,
      jsonApi(({ request }) => refused() ?? useBefore(request)),
    ),
    http.put(
      `${definitionsPath}/set`,
      jsonApi(({ request }) => refused() ?? upload(request)),
    ),
    http.get(
      "*/api/v1/modules",
      jsonApi(
        () =>
          listDenial() ??
          HttpResponse.json({
            items:
              denial() === undefined
                ? [module, downloaders]
                : [module, downloaders].map(({ name, enabled }) => ({
                    name,
                    enabled,
                  })),
          }),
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
