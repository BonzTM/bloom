import { http, HttpResponse, type HttpResponseResolver } from "msw";
import { z } from "zod/v4";
import type {
  BlockedRelease,
  Download,
  DownloadTarget,
  RemovalPlan,
} from "../features/downloads/api/download-schemas.js";
import { viewOf } from "../features/downloads/components/download-format.js";
import { indexerRefusal, mockDownloadersWork } from "./indexer-handlers.js";

type DownloadsMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
}>;

const PAGE = 50;

const sendSchema = z.strictObject({
  release_id: z.string(),
  client_id: z.uuid(),
});

const removeSchema = z.strictObject({
  way: z.enum(["keep_files", "pause", "delete_files"]),
  fingerprint: z.string().optional(),
});

let downloads: readonly Download[] = [];
let acted: string[] = [];
let plan: RemovalPlan = {};
let targets: readonly DownloadTarget[] = [];
let blocked: readonly BlockedRelease[] = [];

export function resetMockDownloads(): void {
  downloads = [];
  acted = [];
  plan = {};
  targets = [];
  blocked = [];
}

export function setMockBlocked(next: readonly BlockedRelease[]): void {
  blocked = next;
}

export function mockBlocked(
  number: number,
  more: Partial<BlockedRelease> = {},
): BlockedRelease {
  return {
    id: `0b6c1a52-93f0-4a6e-9d4c-3f2a7f1b${String(number).padStart(4, "0")}`,
    name: `Release.${String(number)}`,
    site_name: "Site",
    protocol: "torznab",
    blocked_by: "bob",
    blocked_at: "2027-01-02T12:00:00Z",
    ...more,
  };
}

// The mock knows a release by its name.
export function isMockBlocked(name: string): boolean {
  return blocked.some((one) => one.name === name);
}

export function setMockTargets(next: readonly DownloadTarget[]): void {
  targets = next;
}

export function mockTarget(
  name: string,
  protocol: DownloadTarget["protocol"],
): DownloadTarget {
  const letter = name.charCodeAt(0).toString(16).padStart(4, "0");
  return { id: `0b6c1a52-93f0-4a6e-9d4c-3f2a7f1e${letter}`, name, protocol };
}

export function setMockRemovalPlan(next: RemovalPlan): void {
  plan = next;
}

export function setMockDownloads(next: readonly Download[]): void {
  downloads = next;
}

export function mockDownloadsActed(): readonly string[] {
  return acted;
}

export function mockDownload(
  number: number,
  more: Partial<Download> = {},
): Download {
  return {
    id: `0b6c1a52-93f0-4a6e-9d4c-3f2a7f1d${String(number).padStart(4, "0")}`,
    phase: "waiting",
    sent_by: "alice",
    client: {
      id: "0b6c1a52-93f0-4a6e-9d4c-3f2a7f1c0002",
      name: "Alpha",
      kind: "qbittorrent",
      removed: false,
    },
    category: "tv",
    job_name: `bloom-${String(number)}`,
    release: {
      name: `Release.${String(number)}`,
      site_name: "Site",
      protocol: "torznab",
      size: 1_500_000_000,
    },
    created_at: "2027-01-02T12:00:00Z",
    ...more,
  };
}

export function createDownloadHandlers({ jsonApi, denial }: DownloadsMock) {
  const path = "*/api/v1/downloaders/downloads";
  const refused = (): Response | undefined => {
    const no = denial();
    return no?.status === 401 || mockDownloadersWork()
      ? no
      : indexerRefusal(404, "module_disabled");
  };
  const act =
    (
      name: string,
      phases: readonly Download["phase"][],
      change: (old: Download) => readonly Download[],
    ): HttpResponseResolver =>
    ({ params }) => {
      const old = downloads.find(({ id }) => id === params.id);
      const no =
        refused() ??
        (old === undefined ? indexerRefusal(404, "not_found") : undefined);
      if (no !== undefined || old === undefined) {
        return no;
      }
      if (!phases.includes(old.phase)) {
        return indexerRefusal(409, "download_in_other_phase");
      }
      acted.push(`${name} ${old.release.name}`);
      const next = change(old);
      downloads = [...next, ...downloads.filter(({ id }) => id !== old.id)];
      return HttpResponse.json(stored(next[0] ?? old), {
        status: name === "send again" || name === "retry" ? 201 : 200,
      });
    };
  const send: HttpResponseResolver = async ({ request }) => {
    const no = refused();
    const body = sendSchema.parse(await request.json());
    const target = targets.find(({ id }) => id === body.client_id);
    if (no !== undefined || target === undefined) {
      return no ?? indexerRefusal(404, "not_found");
    }
    const name = `Release ${body.release_id.split(".")[1] ?? ""}`;
    const open = downloads.find(
      (one) => one.release.name === name && one.client.id === target.id,
    );
    if (isMockBlocked(name)) {
      return indexerRefusal(409, "release_blocked");
    }
    acted.push(`send ${name} to ${target.name}`);
    if (open !== undefined) {
      return HttpResponse.json(stored(open));
    }
    const next = mockDownload(downloads.length + 1, {
      client: {
        id: target.id,
        name: target.name,
        kind: target.protocol === "newznab" ? "sabnzbd" : "qbittorrent",
        removed: false,
      },
      release: { name, site_name: "Site", protocol: target.protocol },
    });
    downloads = [next, ...downloads];
    return HttpResponse.json(stored(next), { status: 201 });
  };
  const block = (name: string): Response => {
    acted.push(`block ${name}`);
    const before = blocked.find((one) => one.name === name);
    const next = before ?? mockBlocked(blocked.length + 1, { name });
    blocked = [next, ...blocked.filter((one) => one !== before)];
    return HttpResponse.json(next, {
      status: before === undefined ? 201 : 200,
    });
  };
  const blockedPath = "*/api/v1/downloaders/blocked";
  return [
    http.get(
      blockedPath,
      jsonApi(({ request }) => {
        const after = new URL(request.url).searchParams.get("cursor") ?? "0";
        const end = Number(after) + PAGE;
        return (
          refused() ??
          HttpResponse.json({
            items: blocked.slice(Number(after), end),
            next_cursor: end < blocked.length ? String(end) : "",
          })
        );
      }),
    ),
    http.post(
      blockedPath,
      jsonApi(async ({ request }) => {
        const { release_id: id } = z
          .strictObject({ release_id: z.string() })
          .parse(await request.json());
        return refused() ?? block(`Release ${id.split(".")[1] ?? ""}`);
      }),
    ),
    http.delete(
      `${blockedPath}/:id`,
      jsonApi(({ params }) => {
        const old = blocked.find(({ id }) => id === params.id);
        const no =
          refused() ??
          (old === undefined ? indexerRefusal(404, "not_found") : undefined);
        if (no !== undefined || old === undefined) {
          return no;
        }
        acted.push(`unblock ${old.name}`);
        blocked = blocked.filter((one) => one !== old);
        return new HttpResponse(null, { status: 204 });
      }),
    ),
    http.post(
      `${path}/:id/block`,
      jsonApi(({ params }) => {
        const old = downloads.find(({ id }) => id === params.id);
        const no =
          refused() ??
          (old === undefined ? indexerRefusal(404, "not_found") : undefined);
        if (no !== undefined || old === undefined) {
          return no;
        }
        if (old.retry !== undefined || old.removed_at !== undefined) {
          const ended: Download = {
            ...old,
            phase: old.phase === "failed" ? "given_up" : "following",
            handled_at: new Date().toISOString(),
            handled_how: "blocked",
            retry: undefined,
          };
          downloads = downloads.map((one) => (one === old ? ended : one));
        }
        return block(old.release.name);
      }),
    ),
    http.get(
      "*/api/v1/downloaders/targets",
      jsonApi(
        () =>
          refused() ??
          HttpResponse.json({
            items: targets.map((target) => ({
              ...target,
              kind: target.protocol === "newznab" ? "sabnzbd" : "qbittorrent",
            })),
            next_cursor: "",
          }),
      ),
    ),
    http.post(path, jsonApi(send)),
    http.get(
      path,
      jsonApi(({ request }) => {
        const query = new URL(request.url).searchParams;
        const found = downloads.filter(
          (one) => viewOf(one) === query.get("view"),
        );
        const after = found.findIndex(({ id }) => id === query.get("cursor"));
        const page = found.slice(after + 1, after + 1 + PAGE);
        return (
          refused() ??
          HttpResponse.json({
            items: page.map(stored),
            next_cursor:
              after + 1 + PAGE < found.length ? (page.at(-1)?.id ?? "") : "",
          })
        );
      }),
    ),
    http.post(
      `${path}/:id/give-up`,
      jsonApi(
        act("give up", ["waiting", "uncertain", "failed"], (old) => [
          { ...old, phase: "given_up" },
        ]),
      ),
    ),
    http.post(
      `${path}/:id/handled`,
      jsonApi(
        act("handle", ["following"], (old) => [
          { ...old, handled_at: new Date().toISOString(), leftover: undefined },
        ]),
      ),
    ),
    http.get(
      `${path}/:id/removal`,
      jsonApi(() => refused() ?? HttpResponse.json(plan)),
    ),
    http.post(
      `${path}/:id/removal`,
      jsonApi(async (info) => {
        const { way, fingerprint } = removeSchema.parse(
          await info.request.json(),
        );
        const at = new Date().toISOString();
        if (
          fingerprint !==
          (way === "delete_files" ? plan.deletion?.fingerprint : undefined)
        ) {
          return indexerRefusal(422, "validation_failed");
        }
        return act(way, ["following"], (old) => [
          {
            ...old,
            ...(way === "pause"
              ? { handled_at: at, handled_how: "paused" }
              : way === "delete_files"
                ? {
                    removed_at: at,
                    handled_at: at,
                    handled_how:
                      plan.deletion?.trash === true
                        ? "files_trashed"
                        : "files_deleted",
                  }
                : { removed_at: at }),
          },
        ])(info);
      }),
    ),
    http.post(
      `${path}/:id/retry`,
      jsonApi(
        act("retry", ["failed", "following"], (old) => [
          {
            ...old,
            id: crypto.randomUUID(),
            phase: "waiting",
            job: undefined,
            retry: undefined,
          },
          {
            ...old,
            phase: old.phase === "failed" ? "given_up" : "following",
            handled_at: new Date().toISOString(),
            handled_how: "retried",
            retry: undefined,
          },
        ]),
      ),
    ),
    http.post(
      `${path}/:id/send-again`,
      jsonApi(
        act("send again", ["uncertain"], (old) => [
          { ...old, id: crypto.randomUUID(), phase: "waiting" },
          { ...old, phase: "given_up" },
        ]),
      ),
    ),
  ];
}

// The page does not read when a download changed.
function stored(download: Download): Download & { updated_at: string } {
  return {
    ...download,
    ...(isMockBlocked(download.release.name)
      ? {
          blocked: true,
          ...(download.retry === undefined ? {} : { retry: "blocked" }),
        }
      : {}),
    updated_at: download.created_at,
  };
}
