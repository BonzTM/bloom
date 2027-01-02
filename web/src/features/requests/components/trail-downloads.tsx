import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import type { TrailDownload, TrailDownloadStep } from "../api/trail-schemas.js";
import { StepList } from "./trail-steps.js";

const FAILURES: Readonly<
  Record<NonNullable<TrailDownloadStep["failure"]>, string>
> = {
  unreachable: "It did not answer.",
  unauthorized: "It did not accept the stored login or key.",
  refused: "It did not take the release.",
  not_found: "It does not have the release any more.",
  malformed: "It answered with something that Bloom cannot use.",
  internal: "The cause is in Bloom. Its log says more.",
};

const PROBLEMS: ReadonlySet<TrailDownloadStep["step"]> = new Set([
  "download_not_sent",
  "download_unclear",
  "download_failed",
  "download_stopped",
  "download_missing",
]);

// A member gets no name, so the text says what kind of service it was.
function nameOf(step: TrailDownloadStep): string {
  if (step.connection?.kind === "indexer_site") {
    return step.connection.name;
  }
  return step.connection?.name ?? "the download client";
}

function describe(step: TrailDownloadStep): string {
  const client = nameOf(step);
  switch (step.step) {
    case "download_waits":
      return step.failure === undefined ? "Release chosen" : "Waits to be sent";
    case "download_sent":
      return `Sent to ${client}`;
    case "download_not_sent":
      return step.connection === undefined
        ? "Could not be sent"
        : `Could not be sent: ${client}`;
    case "download_unclear":
      return `Nobody knows whether ${client} has it`;
    case "download_runs":
      return `In progress at ${client}`;
    case "download_finished":
      return `Finished at ${client}`;
    case "download_failed":
      return `Failed at ${client}`;
    case "download_stopped":
      return `${step.connection?.name ?? "The download client"} waits for a person`;
    case "download_missing":
      return `Not at ${client} any more`;
    case "download_removed":
      return `Removed from ${client}`;
    case "download_removed_with_files":
      return `Removed from ${client} with its files`;
    case "download_removed_to_trash":
      return `Removed from ${client}, files in its trash`;
    case "download_handled":
      return "Handled by a person";
    case "download_paused":
      return step.connection === undefined
        ? "Paused"
        : `Paused by Bloom at ${client}`;
    case "download_retried":
      return "Sent once more";
    case "download_blocked":
      return "Release blocked";
    case "download_given_up":
      return "Given up by a person";
  }
}

function explain(step: TrailDownloadStep): string | undefined {
  if (step.failure === undefined) {
    return step.step === "download_not_sent"
      ? "The reason was not recorded."
      : undefined;
  }
  if (step.failure === "internal") {
    return FAILURES.internal;
  }
  const reason = FAILURES[step.failure];
  const who = step.connection?.name;
  return step.step === "download_waits" && who !== undefined
    ? `${who}: ${reason}`
    : reason;
}

function partOf({ season, episode }: TrailDownload): string {
  if (season === undefined) {
    return "Download";
  }
  const name = season === 0 ? "Specials" : `Season ${String(season)}`;
  return episode === undefined
    ? `Download of ${name}`
    : `Download of ${name}, episode ${String(episode)}`;
}

// What Bloom itself sent for the title. Only who manages downloads gets the names of the release
// and the folder, and then the page with everything about them is theirs too.
export function TrailDownloads({
  downloads,
}: Readonly<{ downloads: readonly TrailDownload[] }>): ReactNode {
  return downloads.map((download, index) => (
    <section className="trail-request" key={download.id ?? index}>
      <h2>{partOf(download)}</h2>
      {download.release === undefined ? null : (
        <p className="row-detail trail-release">
          {download.release}
          {download.folder === undefined
            ? null
            : ` in ${download.folder}`}.{" "}
          <Link to="/downloads">Open Downloads</Link>
        </p>
      )}
      <StepList
        steps={download.steps.map((step) => ({
          what: describe(step),
          why: explain(step),
          isProblem: PROBLEMS.has(step.step) || step.failure !== undefined,
          at: step.at,
          last_at: step.last_at,
        }))}
      />
    </section>
  ));
}
