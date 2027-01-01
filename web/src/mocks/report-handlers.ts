import {
  http,
  HttpResponse,
  type HttpResponseResolver,
  type JsonBodyType,
} from "msw";
import {
  createReportSchema,
  type ProblemReportDetail as Detail,
} from "../features/reports/api/reports-schemas.js";
import type { ErrorCode } from "./handlers.js";

type Answer = HttpResponse<JsonBodyType>;
type StoredReport = Omit<Detail, "comment_count" | "can_comment">;

const MAX_COMMENTS = 200;

// What the shared mock server lends to the report handlers.
export type ReportKit = Readonly<{
  jsonApi: (resolver: HttpResponseResolver) => HttpResponseResolver;
  denial: () => Answer | undefined;
  handles: () => boolean;
  username: () => string;
  refuse: (status: number, code: ErrorCode) => Answer;
}>;

export const REPORT_OWN = "9f000000-0000-4000-8000-000000000001";
export const REPORT_OTHER = "9f000000-0000-4000-8000-000000000002";

const initial: readonly StoredReport[] = [
  {
    id: REPORT_OTHER,
    kind: "series",
    provider_id: "70523",
    title: "Dark",
    season: 1,
    episode: 3,
    problem: "subtitles",
    text: "The subtitles are from another episode.",
    reporter_username: "alice",
    is_own: false,
    created_at: "2026-12-30T10:00:00Z",
    updated_at: "2026-12-30T10:00:00Z",
    comments: [],
  },
  {
    id: REPORT_OWN,
    kind: "movie",
    provider_id: "603",
    title: "The Matrix",
    problem: "audio",
    text: "No sound after one hour.",
    reporter_username: "admin",
    is_own: true,
    created_at: "2026-12-29T10:00:00Z",
    updated_at: "2026-12-29T10:00:00Z",
    comments: [],
  },
];

let reports = [...initial];
let created = 0;

export function resetMockReports(): void {
  reports = [...initial];
  created = 0;
}

const NOW = "2026-12-31T12:00:00Z";

function mockComment(index: number, author: string, text: string) {
  return {
    id: `9f000000-0000-4000-8000-000000001${String(index).padStart(3, "0")}`,
    author_username: author,
    is_own: false,
    text,
    created_at: NOW,
  };
}

// Somebody else writes while the page is open.
export function addMockComments(id: string, count: number, text: string): void {
  reports = reports.map((report) =>
    report.id === id
      ? {
          ...report,
          comments: Array.from({ length: count }, (_, index) =>
            mockComment(index, "alice", text),
          ),
        }
      : report,
  );
}

export function createReportHandlers(kit: ReportKit) {
  const guarded = (resolver: HttpResponseResolver) =>
    kit.jsonApi((info) => kit.denial() ?? resolver(info));
  const answer = (report: StoredReport): Detail => ({
    ...report,
    comments: report.comments.slice(-MAX_COMMENTS),
    comment_count: report.comments.length,
    can_comment: kit.handles() || report.comments.length < MAX_COMMENTS,
  });
  const visible = () =>
    reports.filter((report) => kit.handles() || report.is_own);
  const change = (
    id: unknown,
    update: (report: StoredReport) => StoredReport,
  ): Answer => {
    const found = visible().find((report) => report.id === id);
    if (found === undefined) {
      return kit.refuse(404, "not_found");
    }
    const next = update(found);
    reports = reports.map((report) => (report.id === id ? next : report));
    return HttpResponse.json(answer(next));
  };
  const handled = (update: (report: StoredReport) => StoredReport) =>
    guarded(({ params }) =>
      kit.handles() ? change(params.id, update) : kit.refuse(403, "forbidden"),
    );
  return [
    http.get(
      "*/api/v1/problem-reports",
      guarded(({ request }) => {
        const all = new URL(request.url).searchParams.get("state") === "all";
        const items = visible()
          .filter((report) => all || report.resolved_at === undefined)
          .map((report) => ({ ...report, comments: undefined }));
        return HttpResponse.json({ items, next_cursor: "" });
      }),
    ),
    http.post(
      "*/api/v1/problem-reports",
      guarded(async ({ request }) => {
        const input = createReportSchema.parse(await request.json());
        if (
          reports.some(
            (report) =>
              report.resolved_at === undefined &&
              input.problem !== "other" &&
              report.kind === input.kind &&
              report.provider_id === input.provider_id &&
              report.problem === input.problem &&
              report.season === input.season &&
              report.episode === input.episode,
          )
        ) {
          return kit.refuse(409, "problem_already_reported");
        }
        created += 1;
        const report: StoredReport = {
          ...input,
          id: `9f000000-0000-4000-8000-0000000001${String(created).padStart(2, "0")}`,
          title: "Reported title",
          reporter_username: kit.username(),
          is_own: true,
          created_at: NOW,
          updated_at: NOW,
          comments: [],
        };
        reports = [report, ...reports];
        return HttpResponse.json(answer(report), { status: 201 });
      }),
    ),
    http.get(
      "*/api/v1/problem-reports/:id",
      guarded(({ params }) => change(params.id, (report) => report)),
    ),
    http.post(
      "*/api/v1/problem-reports/:id/comments",
      guarded(async ({ params, request }) => {
        const body = (await request.json()) as { text: string };
        const full = visible().some(
          (report) =>
            report.id === params.id && report.comments.length >= MAX_COMMENTS,
        );
        if (full && !kit.handles()) {
          return kit.refuse(409, "problem_report_comments_full");
        }
        return change(params.id, (report) => ({
          ...report,
          comments: [
            ...report.comments,
            {
              ...mockComment(report.comments.length, kit.username(), body.text),
              is_own: true,
            },
          ],
        }));
      }),
    ),
    http.post(
      "*/api/v1/problem-reports/:id/resolve",
      handled((report) => ({ ...report, resolved_at: NOW })),
    ),
    http.post(
      "*/api/v1/problem-reports/:id/reopen",
      handled((report) => ({ ...report, resolved_at: undefined })),
    ),
  ];
}
