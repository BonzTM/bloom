import { ApiError } from "../../../lib/api/errors.js";
import type { ProblemKind, ProblemReport } from "../api/reports-schemas.js";

export const PROBLEM_LABELS: Readonly<Record<ProblemKind, string>> = {
  video: "Video",
  audio: "Audio",
  subtitles: "Subtitles",
  other: "Something else",
};

// "Dark, season 1, episode 3": what the report is about.
export function subjectLabel(
  report: Pick<ProblemReport, "title" | "season" | "episode">,
): string {
  return [
    report.title,
    ...(report.season === undefined ? [] : [`season ${String(report.season)}`]),
    ...(report.episode === undefined
      ? []
      : [`episode ${String(report.episode)}`]),
  ].join(", ");
}

const FIELD_MESSAGES: Readonly<Record<string, string>> = {
  provider_id: "The library does not have this title yet.",
  season: "The library does not have this season.",
  episode: "The library does not have this episode.",
  text: "Describe the problem in 1 to 2000 characters.",
};

// What went wrong, and in which field when it is one.
export type ReportFailure = Readonly<{ field?: string; message: string }>;

export function reportFailure(error: unknown): ReportFailure | undefined {
  if (error === null || error === undefined) {
    return undefined;
  }
  if (!(error instanceof ApiError)) {
    return { message: "That did not work. Please try again." };
  }
  switch (error.code) {
    case "problem_already_reported":
      return {
        message:
          "This problem is already reported and still open. You do not need to report it again.",
      };
    case "problem_report_limit_exceeded":
      return {
        message: "You have reached the limit for today. Try again tomorrow.",
      };
    case "problem_report_comments_full":
      return { message: REPORT_FULL };
    case "validation_failed":
      return fieldFailure(error.fields[0]?.field ?? "");
    case undefined:
    default:
      return { message: "That did not work. Please try again." };
  }
}

// No later day changes this, so it must not say that.
export const REPORT_FULL =
  "This report takes no more comments. The people who handle reports can still answer.";

// A handler gets the same code when they open a report again, but for another reason.
export function changeFailure(
  error: unknown,
  action: "comment" | "resolve" | "reopen" | undefined,
): ReportFailure | undefined {
  return action === "reopen" &&
    error instanceof ApiError &&
    error.code === "problem_already_reported"
    ? {
        message:
          "This problem was reported again, and that report is still open. Answer there, or resolve it before you open this one again.",
      }
    : reportFailure(error);
}

function fieldFailure(field: string): ReportFailure {
  const message = FIELD_MESSAGES[field];
  return message === undefined
    ? {
        message: "Something in the form is not right. Check it and try again.",
      }
    : { field, message };
}
