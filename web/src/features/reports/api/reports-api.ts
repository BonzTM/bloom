import type { ApiClient } from "../../../lib/api/http-client.js";
import {
  createReportSchema,
  problemReportDetailSchema,
  problemReportsPageSchema,
  reportCursorSchema,
  reportIdSchema,
  type CreateReportInput,
  type ProblemReportDetail,
  type ProblemReportsPage,
} from "./reports-schemas.js";

const REPORTS_PATH = "api/v1/problem-reports";

// 200 comments and the report itself have 2000 characters each, and JSON writes
// some characters with 6 bytes: 2.4 MB, and the names and dates.
const MAX_REPORT_BYTES = 3_000_000;

function reportPath(id: string): string {
  return `${REPORTS_PATH}/${encodeURIComponent(reportIdSchema.parse(id))}`;
}

// Problem reports. The server decides which ones a person may read.
export class ReportsApi {
  readonly #client: ApiClient;

  constructor(client: ApiClient) {
    this.#client = client;
  }

  list(
    state: "open" | "all",
    cursor: string | undefined,
    signal: AbortSignal,
  ): Promise<ProblemReportsPage> {
    const query = new URLSearchParams({ state });
    if (cursor !== undefined) {
      query.set("cursor", reportCursorSchema.parse(cursor));
    }
    return this.#client.requestJson(
      `${REPORTS_PATH}?${query.toString()}`,
      problemReportsPageSchema,
      { signal, maxResponseBytes: MAX_REPORT_BYTES },
    );
  }

  get(id: string, signal: AbortSignal): Promise<ProblemReportDetail> {
    return this.#client.requestJson(reportPath(id), problemReportDetailSchema, {
      signal,
      maxResponseBytes: MAX_REPORT_BYTES,
    });
  }

  create(input: CreateReportInput): Promise<ProblemReportDetail> {
    return this.#client.requestJson(REPORTS_PATH, problemReportDetailSchema, {
      method: "POST",
      body: createReportSchema.parse(input),
    });
  }

  comment(id: string, text: string): Promise<ProblemReportDetail> {
    return this.#client.requestJson(
      `${reportPath(id)}/comments`,
      problemReportDetailSchema,
      {
        method: "POST",
        body: { text },
        maxResponseBytes: MAX_REPORT_BYTES,
      },
    );
  }

  change(
    id: string,
    action: "resolve" | "reopen",
  ): Promise<ProblemReportDetail> {
    return this.#client.requestJson(
      `${reportPath(id)}/${action}`,
      problemReportDetailSchema,
      { method: "POST", maxResponseBytes: MAX_REPORT_BYTES },
    );
  }
}
