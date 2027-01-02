import { formatDuration } from "../../../components/charts/chart-data.js";
import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError } from "../../../lib/api/errors.js";
import {
  clientReasonText,
  describeClientError,
} from "../../download-clients/components/download-client-errors.js";
import {
  describeQuery,
  siteReasonText,
  sizeText,
} from "../../indexers/components/release-format.js";
import type {
  Download,
  DownloadView,
  RemovalPlan,
} from "../api/download-schemas.js";

type Seeding = NonNullable<RemovalPlan["seeding"]>;

// The view in which the page lists it. ListDownloads on the server has the same rule.
export function viewOf(download: Download): DownloadView {
  const { phase, job, client } = download;
  const state = phase === "following" ? job?.state : undefined;
  if (
    phase === "given_up" ||
    (phase === "following" &&
      (client.removed || download.handled_at !== undefined)) ||
    (state === "finished" &&
      download.leftover !== true &&
      download.removed_at === undefined)
  ) {
    return "ended";
  }
  return phase === "uncertain" ||
    phase === "failed" ||
    state === "failed" ||
    state === "needs_attention" ||
    download.stalled === true ||
    download.leftover === true ||
    download.removed_at !== undefined ||
    download.missing_since !== undefined
    ? "attention"
    : "running";
}

// Whether the client was done with the job. Then it can go from there, and nothing is missing.
function hasEnded({ job }: Download): boolean {
  return (
    job?.state === "finished" ||
    job?.state === "failed" ||
    job?.state === "needs_attention"
  );
}

// Whether somebody can say that they dealt with it: nothing more comes of it by itself.
export function canBeHandled(download: Download): boolean {
  const { phase, client, handled_at: handled, missing_since: gone } = download;
  return (
    phase === "following" &&
    handled === undefined &&
    (hasEnded(download) ||
      gone !== undefined ||
      download.removed_at !== undefined ||
      client.removed)
  );
}

// Whether Bloom can ask the client what a removal would mean.
export function canBeRemoved(download: Download): boolean {
  const { phase, client, removal } = download;
  return (
    phase === "following" &&
    !client.removed &&
    download.missing_since === undefined &&
    download.removed_at === undefined &&
    download.handled_how !== "paused" &&
    removal?.state !== "running"
  );
}

// What the site asks for, and what the torrent has, when the two differ for the reader.
export function seedingText(
  { asked_minutes: time = 0, asked_ratio: ratio = 0, ...has }: Seeding,
  site: string,
): Readonly<{ facts: string; isShort: boolean }> {
  const asks = [
    ...(time > 0 ? [`${formatDuration(time * 60)} of seeding`] : []),
    ...(ratio > 0 ? [`a ratio of ${String(ratio)}`] : []),
  ].join(" and ");
  return {
    facts: `${site} asks for ${asks}. This torrent has ${formatDuration(has.minutes * 60)} and a ratio of ${String(has.ratio)}.`,
    isShort: has.minutes < time || has.ratio < ratio,
  };
}

// Where a removal stands whose answer did not come.
export function removalText({ removal, client }: Download): string | undefined {
  const pause = removal?.way === "pause";
  if (
    removal !== undefined &&
    !["pause", "keep_files", "delete_files"].includes(removal.way)
  ) {
    return `${client.name} gave no clear answer to something that this version of Bloom does not know. Look at the job there.`;
  }
  const what = removal?.way === "delete_files" ? "it with its files" : "it";
  switch (removal?.state) {
    case "running":
      return `Bloom asked ${client.name} to ${pause ? "pause" : "remove"} ${what}, and has no answer yet.`;
    case "unclear":
      return `${client.name} gave no clear answer to the ${pause ? "pause" : "removal"}. Bloom looks when it answers again.`;
    case "failed":
      return `The ${pause ? "pause" : "removal"} did not get through. ${client.name} goes on with the job.`;
    case undefined:
      return undefined;
  }
}

// Whether its files are where the client put them. A newer version can have done something else with
// them, and its words for that begin with "files_".
export function knowsItsFiles(download: Download): boolean {
  return filesFate(download)?.startsWith("files_") !== true;
}

// What happened to its files. A retry changes who dealt with the download, and not this.
export function filesFate(download: Download): string | undefined {
  return download.files_gone ?? download.handled_how;
}

// Whether its files went with the job, and Bloom has seen it.
export function isDeleted(download: Download): boolean {
  const how = filesFate(download);
  return how === "files_deleted" || how === "files_trashed";
}

// Whether the client has the job no more, although it was not done.
export function isMissing(download: Download): boolean {
  return download.missing_since !== undefined && !hasEnded(download);
}

// Whether the page offers to block its release. What waits or runs well has other ways.
export function canBeBlocked(download: Download): boolean {
  return download.blocked !== true && viewOf(download) !== "running";
}

// Whether it waits for a turn in which Bloom ends it, because somebody blocked the release.
export function waitsBlocked({ phase, blocked }: Download): boolean {
  return phase === "waiting" && blocked === true;
}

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

export function stateOf(download: Download): State {
  const { phase, job, stalled } = download;
  if (download.removed_at !== undefined) {
    return { label: "Removed", tone: "neutral" };
  }
  if (download.handled_how === "paused") {
    return JOBS.paused; // The next look comes later.
  }
  if (isMissing(download)) {
    return { label: "Missing", tone: "danger" };
  }
  if (waitsBlocked(download)) {
    return { label: "Blocked", tone: "danger" };
  }
  if (stalled === true) {
    return { label: "Stalled", tone: "warning" };
  }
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

const NO_RETRY: Readonly<
  Record<string, (client: string, site: string) => string>
> = {
  client_removed: (client) =>
    `${client} was removed from Bloom. To send the release again, search for it.`,
  release_gone: (_, site) =>
    `${site} does not have this file for Bloom any more. Search for the release again.`,
  still_at_client: (client) =>
    `The torrent is still at ${client}, which takes no torrent twice. Start it again there, or remove it with Remove…. Then you can retry it.`,
};

// Why a failed or missing download cannot be sent once more. The server has the rule. The page
// says with its own link that the release is blocked.
export function noRetryText({
  retry,
  client,
  release,
}: Download): string | undefined {
  return retry === undefined || retry === "possible" || retry === "blocked"
    ? undefined
    : (NO_RETRY[retry]?.(client.name, release.site_name) ??
        "Bloom cannot send it again. Search for the release.");
}

// How much is missing, while it says something.
export function progressText({
  job,
  removed_at: removed,
}: Download): string | undefined {
  const size = job?.size ?? 0;
  const left = job?.state === "finished" ? 0 : (job?.left ?? 0);
  return size === 0 || left === 0 || removed !== undefined
    ? undefined
    : `${sizeText(left)} of ${sizeText(size)} left`;
}

// What a person needs of a job that ended: where its files are, or why it failed.
export function endText(download: Download): string | undefined {
  const { job } = download;
  if (!knowsItsFiles(download) || download.files_unclear === true) {
    return undefined; // The line about the removal says what is to say about its files.
  }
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
  release_blocked:
    "This release, or the same torrent from another site, was blocked. So Bloom did not send it.",
  internal: "Bloom had an error. Look at its log.",
};

const SITE = "site_";

// Why it waits, was not sent, or is uncertain.
export function reasonText(download: Download): string | undefined {
  const { phase, reason = "", client, release } = download;
  if (waitsBlocked(download)) {
    return "Somebody blocked this release, so Bloom does not send it.";
  }
  if (
    reason === "release_blocked" &&
    phase === "failed" &&
    release.protocol === "newznab"
  ) {
    return "This release was blocked. So Bloom did not send it.";
  }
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

// Whether a send that failed can have been stored all the same: no answer came, or not one
// of Bloom itself.
export function canHaveArrived(error: unknown): boolean {
  return (
    !(error instanceof ApiError) ||
    error.status === undefined ||
    error.status >= 500
  );
}

// Why Bloom itself refused a send.
export function describeSendRefusal(error: unknown, client: string): string {
  const because = (reason: string) => `Nothing was sent. ${reason}`;
  if (error instanceof ApiError) {
    if (error.fields.some(({ field }) => field === "client_id")) {
      return because(`${client} does not take this kind of release.`);
    }
    switch (error.code) {
      case "search_expired":
        return because("This result is from yesterday. Search again.");
      case "not_found":
        return because(
          `This result or ${client} is not there any more. Search again.`,
        );
      case "release_blocked":
        return because("Somebody blocked this release.");
      case "module_disabled":
        return because("Downloaders was turned off in the meantime.");
      case undefined:
      default:
        break;
    }
  }
  return because(describeAuthorityError(error, "Try again.") ?? "Try again.");
}

// Why a result of a search was not blocked.
export function describeBlockRefusal(error: unknown): string {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "search_expired":
      case "not_found":
        return "This result is not there any more, so nothing was blocked. Search again.";
      case "module_disabled":
        return "Downloaders was turned off in the meantime, so nothing was blocked.";
      case undefined:
      default:
        break;
    }
  }
  return describeAuthorityError(error, "That did not work. Try again.") ?? "";
}

export function describeUnblockError(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "not_found":
        return "Somebody unblocked this release before you.";
      case "module_disabled":
        return "Downloaders was turned off in the meantime, so nothing was done.";
      case undefined:
      default:
        break;
    }
  }
  return describeAuthorityError(error, "That did not work. Try again.");
}

export function describeActionError(
  error: unknown,
  { client }: Pick<Download, "client">,
): string | undefined {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "download_in_other_phase":
        return "This download has changed in the meantime, so nothing was done. The list shows its state now.";
      case "download_files_changed":
        return "The files have changed since the question, or it was open for more than 10 minutes. So nothing was deleted. Choose Remove again to see what is there now.";
      case "download_removal_changed":
        return `The job has changed since the question, so nothing was done. Choose Remove again to see what ${client.name} can do now.`;
      case "download_client_check_failed":
        return `Nothing was removed. ${describeClientError(error) ?? ""}`.trim();
      case "download_cannot_be_retried":
        return "Bloom cannot send it again, so nothing was done. The list says why.";
      case "release_blocked":
        return "Somebody blocked this release, so nothing was sent.";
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
