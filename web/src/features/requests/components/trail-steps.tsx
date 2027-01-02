import type { ReactNode } from "react";
import { formatExact } from "../../../lib/when.js";
import type { MediaKind } from "../api/requests-schemas.js";
import type { TrailItem, TrailStep } from "../api/trail-schemas.js";
import { RequestProgress } from "./request-progress.js";
import {
  seasonsLabel,
  statusBadgeClass,
  statusLabel,
  titleWithYear,
} from "./request-format.js";

const FAILURES: Readonly<Record<NonNullable<TrailStep["failure"]>, string>> = {
  unreachable: "It did not answer.",
  unauthorized: "It rejected the stored API key.",
  refused: "It refused the title.",
  not_found: "It does not know the title, or an option of the request profile.",
  malformed:
    "It answered, but not like this kind of service. A login page or a proxy can be in the way.",
  internal: "The cause is in Bloom. Its log says more.",
};

const PROBLEMS: ReadonlySet<TrailStep["step"]> = new Set([
  "send_failed",
  "no_download",
  "check_failed",
  "failed",
]);

// What happened in a step. A member gets no name, so the text says what kind of
// service it was where that is clear.
export function describeStep(step: TrailStep): string {
  const name = step.connection?.name;
  const manager = name ?? "the download manager";
  switch (step.step) {
    case "requested":
      return "Requested";
    case "approved":
      return "Approved";
    case "sent":
      return `Sent to ${manager}`;
    case "send_failed":
      return `Could not be sent to ${manager}`;
    case "no_download":
      return `No download at ${manager}`;
    case "check_failed":
      return `${name ?? "A service"} could not say whether it is there`;
    case "available":
      return "Available";
    case "failed":
      return name === undefined ? "Failed" : `Failed at ${name}`;
    case "declined":
      return "Declined";
    case "cancelled":
      return "Cancelled";
    case "closed":
      return "Closed by an approver";
  }
}

function explainStep(step: TrailStep): string | undefined {
  if (step.failure !== undefined) {
    const again = step.step === "check_failed" ? " Bloom asks again." : "";
    return FAILURES[step.failure] + again;
  }
  if (step.step === "no_download") {
    return "It has the title, but nothing is downloading and there is no file.";
  }
  return PROBLEMS.has(step.step) ? "The reason was not recorded." : undefined;
}

export function TrailRequest({
  item,
  kind,
  accountId,
}: Readonly<{
  item: TrailItem;
  kind: MediaKind;
  accountId: string;
}>): ReactNode {
  const seasons = seasonsLabel({
    kind,
    seasons: item.seasons.map((number) => ({ number, status: "pending" })),
  });
  const what = seasons === "" ? "Request" : seasons;
  return (
    <section className="trail-request">
      <h2>
        {item.requester_username === undefined
          ? what
          : `${what} for ${item.requester_username}`}{" "}
        <span className={statusBadgeClass(item.status)}>
          {statusLabel(item.status)}
        </span>
      </h2>
      <StepList
        steps={item.steps.map((step) => ({
          what: describeStep(step),
          why: explainStep(step),
          isProblem: PROBLEMS.has(step.step),
          at: step.at,
          last_at: step.last_at,
        }))}
      />
      {item.status === "processing" ? (
        <RequestProgress
          accountId={accountId}
          requestId={item.request_id}
          title={titleWithYear(item)}
          live
        />
      ) : null}
    </section>
  );
}

type StepView = Readonly<{
  what: string;
  why: string | undefined;
  isProblem: boolean;
  at?: string | undefined;
  last_at?: string | undefined;
}>;

// The steps of a request or of a download, oldest first, each with its time.
export function StepList({
  steps,
}: Readonly<{ steps: readonly StepView[] }>): ReactNode {
  return (
    <ol className="trail-steps" aria-label="Steps">
      {steps.map((step, index) => (
        <li
          key={index}
          className={step.isProblem ? "trail-problem" : undefined}
        >
          <span className="trail-what">{step.what}</span>
          <StepTime at={step.at} last_at={step.last_at} />
          {step.why === undefined ? null : (
            <span className="row-detail">{step.why}</span>
          )}
        </li>
      ))}
    </ol>
  );
}

function StepTime({
  at,
  last_at: last,
}: Pick<StepView, "at" | "last_at">): ReactNode {
  if (at === undefined && last !== undefined) {
    return (
      <span className="row-detail">
        Last seen <time dateTime={last}>{formatExact(last)}</time>
      </span>
    );
  }
  return (
    <span className="row-detail">
      {at === undefined ? (
        "Time not recorded"
      ) : (
        <time dateTime={at}>{formatExact(at)}</time>
      )}
      {last === undefined ? null : (
        <>
          , last seen <time dateTime={last}>{formatExact(last)}</time>
        </>
      )}
    </span>
  );
}
