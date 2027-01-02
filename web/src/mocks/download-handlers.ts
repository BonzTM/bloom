import { http, HttpResponse, type HttpResponseResolver } from "msw";
import type {
  Download,
  DownloadView,
} from "../features/downloads/api/download-schemas.js";
import { indexerRefusal, mockDownloadersWork } from "./indexer-handlers.js";

type DownloadsMock = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Response | undefined;
}>;

const PAGE = 50;

let downloads: readonly Download[] = [];
let acted: string[] = [];

export function resetMockDownloads(): void {
  downloads = [];
  acted = [];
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

// As the server: each download is in one view.
function viewOf({ phase, job, client }: Download): DownloadView {
  const state = phase === "following" ? job?.state : undefined;
  if (
    phase === "given_up" ||
    state === "finished" ||
    (phase === "following" && client.removed)
  ) {
    return "ended";
  }
  return phase === "uncertain" ||
    phase === "failed" ||
    state === "failed" ||
    state === "needs_attention"
    ? "attention"
    : "running";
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
        status: name === "send again" ? 201 : 200,
      });
    };
  return [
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
  return { ...download, updated_at: download.created_at };
}
