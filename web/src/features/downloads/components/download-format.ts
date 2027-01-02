import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import { clientReasonText } from "../../download-clients/components/download-client-errors.js";
import {
  describeQuery,
  siteReasonText,
  sizeText,
} from "../../indexers/components/release-format.js";
import type { Download } from "../api/download-schemas.js";

type Tone = "neutral" | "info" | "success" | "warning" | "danger";

type State = Readonly<{ label: string; tone: Tone }>;

const PHASES: Readonly<Record<Exclude<Download["phase"], "following">, State>> =
  {
    waiting: { label: "Waiting", tone: "neutral" },
    sending: { label: "Being sent", tone: "info" },
    uncertain: { label: "Uncertain", tone: "warning" },
    failed: { label: "Not sent", tone: "danger" },
    given_up: { label: "Given up", tone: "neutral" },
  };

const JOBS: Readonly<Record<NonNullable<Download["job"]>["state"], State>> = {
  queued: { label: "In the queue", tone: "neutral" },
  downloading: { label: "Downloading", tone: "info" },
  paused: { label: "Paused", tone: "neutral" },
  processing: { label: "Processing", tone: "info" },
  finished: { label: "Finished", tone: "success" },
  needs_attention: { label: "Needs attention", tone: "warning" },
  failed: { label: "Failed", tone: "danger" },
  unknown: { label: "Unknown", tone: "neutral" },
};

export function stateOf({ phase, job }: Download): State {
  if (phase !== "following") {
    return PHASES[phase];
  }
  return job === undefined
    ? { label: "At the client", tone: "info" }
    : JOBS[job.state];
}

// What a person calls it: the title whose page the search came from, or else the release.
export function nameOf({ title, release }: Download): string {
  return title?.name === undefined || title.name === ""
    ? release.name
    : describeQuery({
        kind: "text",
        text: title.name,
        year: title.year,
        season: title.season,
        episode: title.episode,
      });
}

// How much is missing, while it says something.
export function progressText({ job }: Download): string | undefined {
  const size = job?.size ?? 0;
  const left = job?.state === "finished" ? 0 : (job?.left ?? 0);
  return size === 0 || left === 0
    ? undefined
    : `${sizeText(left)} of ${sizeText(size)} left`;
}

// What a person needs of a job that ended: where its files are, or why it failed.
export function endText({ job }: Download): string | undefined {
  if (job?.state === "finished") {
    return job.location === undefined ? undefined : `In ${job.location}`;
  }
  return job?.state === "failed" || job?.state === "needs_attention"
    ? job.failure
    : undefined;
}

const PROBLEMS: Readonly<Record<string, string>> = {
  invalid_size: "Its size is not a number.",
  no_id: "The client gave it no ID.",
};

// Why the last answer about it was of no use.
export function problemText({ job }: Download): string | undefined {
  return job?.problem === undefined
    ? undefined
    : `${PROBLEMS[job.problem] ?? "Bloom could not read what the client said about it."} The rest is from before.`;
}

const REASONS: Readonly<Record<string, string>> = {
  already_there:
    "The client has this torrent already, and not from Bloom. So Bloom leaves it alone.",
  merges_trackers:
    "qBittorrent merges trackers, so Bloom gives it no torrents. Turn off that setting there.",
  other_protocol: "The client takes another kind of release now.",
  unusable_file: "The site sent a file that no client can use.",
  rejected: "The client refused the file. Look at its log.",
  internal: "Bloom had an error. Look at its log.",
};

const SITE = "site_";

// Why it waits, was not sent, or is uncertain.
export function reasonText({
  phase,
  reason = "",
  client,
  release,
}: Download): string | undefined {
  if (phase === "uncertain") {
    return uncertainText(reason, client.name);
  }
  if (reason === "" || (phase !== "waiting" && phase !== "failed")) {
    return undefined;
  }
  if (reason.startsWith(SITE)) {
    return siteReasonText(reason.slice(SITE.length), release.site_name);
  }
  return (
    REASONS[reason] ?? clientReasonText(reason) ?? "It did not work this time."
  );
}

function uncertainText(reason: string, client: string): string {
  if (reason === "restored") {
    return `It waited in the backup that was restored, so ${client} can have it from before.`;
  }
  return reason === "interrupted"
    ? `Bloom ended while it sent this, so ${client} can have it.`
    : `${client} gave no clear answer, so it can have it.`;
}

export function describeSendError(error: unknown, client: string): string {
  if (error instanceof ApiError) {
    if (error.fields.some(({ field }) => field === "client_id")) {
      return `${client} does not take this kind of release.`;
    }
    switch (error.code) {
      case "search_expired":
        return "This result is from yesterday. Search again.";
      case "not_found":
        return `This result or ${client} is not there any more. Search again.`;
      case "module_disabled":
        return "Downloaders was turned off in the meantime, so nothing was sent.";
      case undefined:
      default:
        break;
    }
  }
  const noAnswer =
    !(error instanceof ApiError) ||
    error.kind === "network" ||
    error.kind === "aborted";
  const text = `${noAnswer ? "No answer came." : "That did not work."} Try again: the same release is not sent twice.`;
  return noAnswer ? text : (describeAuthorityError(error, text) ?? text);
}

export function describeActionError(
  error: unknown,
  { client }: Pick<Download, "client">,
): string | undefined {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "download_in_other_phase":
        return "This download has changed in the meantime, so nothing was done. The list shows its state now.";
      case "download_open":
        return `Another download of this release runs at ${client.name}, so nothing was sent.`;
      case "download_client_changed":
        return `${client.name} takes another kind of release now, so nothing was sent.`;
      case "not_found":
        return "This download or its client is not there any more.";
      case "module_disabled":
        return "Downloaders was turned off in the meantime, so nothing was done.";
      case undefined:
      default:
        break;
    }
  }
  return describeAuthorityError(error, "That did not work. Try again.");
}
