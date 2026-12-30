import type { MetadataSeason } from "../api/metadata-schemas.js";

export type SeasonBadge = Readonly<{ label: string; className: string }>;

// One word on what the library holds of a season, or on who is getting it.
// Being held comes first: a complete season needs nothing more.
export function seasonBadge(season: MetadataSeason): SeasonBadge {
  if (season.availability === "available") {
    return { label: "Available", className: "badge badge-success" };
  }
  if (season.requested === "processing") {
    return { label: "Processing", className: "badge badge-info" };
  }
  if (season.requested === "requested") {
    return { label: "Requested", className: "badge badge-warning" };
  }
  if (season.availability === "partial") {
    return { label: "Partial", className: "badge badge-info" };
  }
  if (season.episodes_aired === 0) {
    return { label: "Not aired yet", className: "badge badge-neutral" };
  }
  return { label: "Missing", className: "badge badge-neutral" };
}

// "3 of 8 episodes", or "8 episodes" when the library holds none.
export function seasonEpisodes(season: MetadataSeason): string {
  const total = Math.max(season.episodes_aired, season.episodes_available);
  if (season.episodes_available > 0) {
    return `${String(season.episodes_available)} of ${plural(total)}`;
  }
  return plural(season.episode_count);
}

function plural(count: number): string {
  return `${String(count)} ${count === 1 ? "episode" : "episodes"}`;
}

// A season an ordinary profile can still ask for: not complete, and not on
// its way already.
export function isRequestable(season: MetadataSeason): boolean {
  return season.availability !== "available" && season.requested === "none";
}
