import type { ReactNode } from "react";
import type { MetadataSeason } from "../api/metadata-schemas.js";
import { seasonBadge, seasonEpisodes } from "./season-status.js";

// The seasons of a series that needs no request, each with what is held.
export function SeasonList({
  seasons,
}: Readonly<{ seasons: readonly MetadataSeason[] }>): ReactNode {
  return (
    <ul className="season-list" aria-label="Seasons">
      {seasons.map((season) => (
        <li key={season.number}>
          <SeasonFacts season={season} />
        </li>
      ))}
    </ul>
  );
}

export function SeasonFacts({
  season,
}: Readonly<{ season: MetadataSeason }>): ReactNode {
  const badge = seasonBadge(season);
  return (
    <>
      <span className="season-name">
        {season.name}
        <span className="row-detail">
          {seasonEpisodes(season)}
          {season.availability === "partial" && season.requested !== "none"
            ? " · Partial"
            : null}
        </span>
      </span>{" "}
      <span className={badge.className}>{badge.label}</span>
    </>
  );
}
