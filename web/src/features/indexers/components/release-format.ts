import { describeAuthorityError } from "../../../lib/api/authority-errors.js";
import { ApiError, type SitePause } from "../../../lib/api/errors.js";
import type { MetadataDetails } from "../../requests/api/metadata-schemas.js";
import type { IndexerProtocol } from "../api/indexer-schemas.js";
import {
  MAX_TEXT_BYTES,
  type ReleaseQuery,
  type ReleaseSearch,
  type SearchedSite,
} from "../api/release-schemas.js";

// What a site or the network can repair without anybody at Bloom.
const PASSING: Readonly<Record<string, string>> = {
  limited: "It says that there were too many calls.",
  unavailable: "It does not answer.",
  timeout: "It took too long to answer.",
  too_large: "Its answer is too large to read.",
  rejected: "It refuses this search.",
  malformed: "Its answer is not one of an indexer.",
  certificate: "Its certificate is not valid.",
  needs_helper: "It has a bot check, which Bloom cannot pass without a helper.",
  helper_unreachable:
    "It has a bot check, and the helper for it does not answer.",
  helper_failed: "The helper could not pass its bot check.",
  bot_check_stays:
    "It shows its bot check again right after the helper has passed it.",
};

// Why a site failed, in one sentence.
export function failureText({ reason = "", host }: SearchedSite): string {
  if (reason === "unauthorized") {
    return "It refuses the API key of Bloom.";
  }
  if (reason === "host_not_allowed") {
    return `It sends Bloom to ${host ?? "another address"}, which is not allowed.`;
  }
  return PASSING[reason] ?? "Its settings in Bloom do not work any more.";
}

// Whether the cause stays until somebody changes the settings of the site.
export function needsOperator({ state, reason }: SearchedSite): boolean {
  return (
    (state === "failed" || state === "waits") &&
    reason !== undefined &&
    PASSING[reason] === undefined
  );
}

const SKIPPED: Readonly<Record<string, string>> = {
  unreadable: "not readable",
  no_title: "without a title",
  no_link: "without a link",
  invalid_size: "with a size that is no number",
  repeats_secret: "with the API key in it",
  cut_off: "cut off, so more can be missing",
};

export function skippedText(skipped: SearchedSite["skipped"]): string {
  const reasons = Object.entries(skipped);
  if (reasons.length === 0) {
    return "";
  }
  const total = reasons.reduce((sum, [, count]) => sum + count, 0);
  const parts = reasons.map(
    ([reason, count]) =>
      `${String(count)} ${SKIPPED[reason] ?? "for another reason"}`,
  );
  return `${String(total)} skipped: ${parts.join(", ")}.`;
}

// Why there is no file, in the words of somebody who wanted to save it.
const NO_FILE: Readonly<Record<string, string>> = {
  gone: "does not have this file any more.",
  malformed: "sent something else, such as a web page.",
  too_large: "sent a file that is too large. Bloom takes at most 32 MiB.",
  rejected: "refuses this file.",
  unauthorized: "refuses the API key of Bloom.",
  limited: "says that there were too many calls.",
  limit_or_key: "refuses the call, after too many calls or because of the key.",
  unknown_answer: "answered in a way that Bloom does not know.",
  unavailable: "does not answer.",
  timeout: "took too long to answer.",
  needs_helper: "has a bot check, which Bloom cannot pass without a helper.",
  helper_unreachable: "has a bot check, and the helper for it does not answer.",
  helper_failed: "has a bot check that the helper could not pass.",
  bot_check_stays:
    "shows its bot check again right after the helper has passed it.",
  bot_check_elsewhere:
    "keeps this file at a host with a bot check, which Bloom cannot pass.",
};

function saveErrors(site: string): Readonly<Record<string, string>> {
  const busy = `Bloom is still busy with ${site}. Try again in a minute.`;
  return {
    search_expired: "This result is from yesterday. Search again.",
    release_moved: `The settings of ${site} have changed since this search. Search again.`,
    indexer_site_off: `${site} is turned off.`,
    indexer_site_busy: busy,
    indexer_bot_check_running: `The helper is still at the bot check of ${site}. Try again in a minute.`,
    indexer_signed_in_again: `Bloom had to sign in at ${site} first. Try again in a minute.`,
    indexer_site_changed: busy,
    not_found: "This result is not there any more. Search again.",
  };
}

export function describeSaveError(error: unknown, site: string): string {
  if (error instanceof ApiError) {
    const { code, siteCheck } = error;
    if (siteCheck?.reason === "host_not_allowed") {
      return `${site} sends Bloom to ${siteCheck.host ?? "another address"}, which is not allowed.`;
    }
    if (siteCheck !== undefined) {
      return `${site} ${NO_FILE[siteCheck.reason] ?? "has settings in Bloom that do not work any more."}`;
    }
    const known = code === undefined ? undefined : saveErrors(site)[code];
    if (known !== undefined) {
      return known;
    }
  }
  return (
    describeAuthorityError(error, "The file did not arrive. Try again.") ??
    "The file did not arrive. Try again."
  );
}

// Why Bloom does not ask the site now. The page adds until when.
export function pauseText({ reason }: SitePause, site: string): string {
  return reason === "daily_limit"
    ? `The daily limit of files of ${site} is reached.`
    : `Bloom waits after a failure: ${site} ${NO_FILE[reason] ?? "did not work."}`;
}

// Why a download got no file from its site, by the reason that Bloom gives for it.
export function siteReasonText(reason: string, site: string): string {
  const known: Readonly<Record<string, string>> = {
    off: `${site} is turned off. Bloom goes on when it is on again.`,
    removed: `${site} was removed from Bloom.`,
    moved: `The settings of ${site} have changed since the search. Search again.`,
    changed: `The settings of ${site} have just changed.`,
    daily_limit: `The daily limit of files of ${site} is reached.`,
    waits: `Bloom waits after a failure of ${site}.`,
    blocked: `${site} sends Bloom to an address that is not allowed.`,
    wrong_protocol: `${site} sent another kind of release.`,
  };
  return (
    known[reason] ??
    `${site} ${NO_FILE[reason] ?? "has settings in Bloom that do not work any more."}`
  );
}

export function countText(count: number, one: string, more: string): string {
  return `${count.toLocaleString("en")} ${count === 1 ? one : more}`;
}

// What came of a search as a whole. Nothing found is an answer, and no answer is none.
export function summaryText({ finished, found, sites }: ReleaseSearch): string {
  const ended = sites.filter(({ state }) => state !== "searching");
  const answered = ended.filter(({ state }) => state === "done");
  const missing = ended
    .filter(({ state }) => state !== "done")
    .map(({ name }) => name);
  const without =
    missing.length === 0 ? "" : ` Without an answer: ${missing.join(", ")}.`;
  if (!finished) {
    return `Searching. ${found === 0 ? "No result" : countText(found, "result", "results")} so far. ${String(ended.length)} of ${countText(sites.length, "site has", "sites have")} ended.${without}`;
  }
  if (sites.length === 0) {
    return "No site is on, so Bloom asked nobody.";
  }
  if (answered.length === 0) {
    return "No site answered.";
  }
  if (found === 0) {
    return missing.length === 0
      ? "Nothing found."
      : `Nothing found at the sites that answered.${without}`;
  }
  return `${countText(found, "result", "results")}.${without}`;
}

const PROTOCOLS: Readonly<Record<IndexerProtocol, string>> = {
  newznab: "Usenet",
  torznab: "Torrent",
};

export function releaseKind(protocol: IndexerProtocol): string {
  return PROTOCOLS[protocol];
}

const UNITS = ["B", "KB", "MB", "GB", "TB"] as const;

// Powers of 1000, as the sites and the makers of disks count.
export function sizeText(bytes: number | undefined): string {
  if (bytes === undefined) {
    return "";
  }
  const step = Math.min(
    Math.floor(Math.log10(Math.max(bytes, 1)) / 3),
    UNITS.length - 1,
  );
  const value = bytes / 1000 ** step;
  return `${value.toLocaleString("en", { maximumFractionDigits: value < 10 && step > 0 ? 1 : 0 })} ${UNITS[step] ?? ""}`;
}

export function textBytes(text: string): number {
  return new TextEncoder().encode(text).length;
}

// Cuts a long title at a whole letter. A search by ID does not need the rest.
function shortTitle(title: string): string {
  let short = "";
  for (const letter of title) {
    if (textBytes(short + letter) > MAX_TEXT_BYTES) {
      break;
    }
    short += letter;
  }
  return short;
}

const IMDB_ID = /^tt[0-9]{1,10}$/u;
const NUMBER_ID = /^[1-9][0-9]{0,9}$/u;
const FIRST_YEAR = 1870;

// The search for the title of a title page, before a season or an episode is chosen.
export function titleQuery(
  title: Readonly<{
    kind: "movie" | "series";
    provider_id: string;
    title: string;
    year: number;
    details: Pick<MetadataDetails, "imdb_id" | "tvdb_id">;
  }>,
): ReleaseQuery {
  const { imdb_id: imdb, tvdb_id: tvdb } = title.details;
  return {
    kind: title.kind,
    text: shortTitle(title.title),
    ...(title.year >= FIRST_YEAR ? { year: title.year } : {}),
    ...(IMDB_ID.test(imdb) ? { imdb_id: imdb } : {}),
    ...(NUMBER_ID.test(title.provider_id)
      ? { tmdb_id: title.provider_id }
      : {}),
    ...(title.kind === "series" && tvdb !== undefined && NUMBER_ID.test(tvdb)
      ? { tvdb_id: tvdb }
      : {}),
  };
}

// Where the button of a title page leads. The page there reads the title by itself, so the
// link works in a new tab too.
export function findReleasesPath(
  kind: "movie" | "series",
  providerId: string,
): string {
  return `/releases?${new URLSearchParams({ [kind]: providerId }).toString()}`;
}

export function describeQuery({
  text = "",
  year,
  season,
  episode,
}: ReleaseQuery): string {
  return [
    text,
    year === undefined ? "" : `(${String(year)})`,
    season === undefined ? "" : `season ${String(season)}`,
    episode === undefined ? "" : `episode ${String(episode)}`,
  ]
    .filter((part) => part !== "")
    .join(" ");
}
