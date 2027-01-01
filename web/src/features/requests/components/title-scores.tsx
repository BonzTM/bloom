import type { ReactNode } from "react";
import type { MetadataDetails, TitleRatings } from "../api/metadata-schemas.js";
import { formatScore, formatVotes } from "./detail-format.js";

type ScoreSource =
  | "tmdb"
  | "imdb"
  | "rt-fresh"
  | "rt-rotten"
  | "metacritic-high"
  | "metacritic-mid"
  | "metacritic-low";

type Score = Readonly<{
  source: ScoreSource;
  label: string;
  value: string;
  note: string;
}>;

type TitleScoresProps = Readonly<{
  details: Pick<MetadataDetails, "vote_average" | "vote_count">;
  // Undefined while the outside scores load, or when they failed.
  ratings: TitleRatings | undefined;
}>;

// The scores above the facts of a title page: TMDB's user score,
// then IMDb, Rotten Tomatoes, and Metacritic when a source knows them.
export function TitleScores({ details, ratings }: TitleScoresProps): ReactNode {
  const scores = collectScores(details, ratings);
  if (scores.length === 0) {
    return null;
  }
  return (
    <ul className="title-scores" aria-label="Scores">
      {scores.map((score) => (
        <li
          key={score.label}
          className="title-score-item"
          title={
            score.note === "" ? score.label : `${score.label} · ${score.note}`
          }
        >
          <ScoreIcon source={score.source} />
          <span className="title-score-value">{score.value}</span>{" "}
          <span className="visually-hidden title-score-label">
            {score.label}
          </span>
          {score.note === "" ? null : (
            <span className="visually-hidden title-score-note">
              {" "}
              {score.note}
            </span>
          )}
        </li>
      ))}
    </ul>
  );
}

function collectScores(
  details: TitleScoresProps["details"],
  ratings: TitleRatings | undefined,
): Score[] {
  const scores: Score[] = [];
  if (details.vote_count > 0) {
    scores.push({
      source: "tmdb",
      label: "TMDB",
      value: formatScore(details.vote_average),
      note: "user score",
    });
  }
  if (ratings?.imdb !== undefined) {
    scores.push({
      source: "imdb",
      label: "IMDb",
      value: ratings.imdb.score.toFixed(1),
      note:
        ratings.imdb.votes > 0
          ? `${formatVotes(ratings.imdb.votes)} votes`
          : "",
    });
  }
  if (ratings?.rotten_tomatoes !== undefined) {
    const pct = Math.round(ratings.rotten_tomatoes.score);
    scores.push({
      source: pct >= 60 ? "rt-fresh" : "rt-rotten",
      label: "Rotten Tomatoes",
      value: `${String(pct)}%`,
      note: "critics",
    });
  }
  if (ratings?.metacritic !== undefined) {
    const score = Math.round(ratings.metacritic.score);
    scores.push({
      source: metacriticSource(score),
      label: "Metacritic",
      value: String(score),
      note: "",
    });
  }
  return scores;
}

function metacriticSource(score: number): ScoreSource {
  if (score >= 61) {
    return "metacritic-high";
  }
  if (score >= 40) {
    return "metacritic-mid";
  }
  return "metacritic-low";
}

// Pure-vector source marks (no <text> nodes so assistive tech and textContent
// read only the visible score and label).
function ScoreIcon({ source }: Readonly<{ source: ScoreSource }>): ReactNode {
  return (
    <span className={`title-score-icon icon-${source}`} aria-hidden="true">
      <ScoreSvg source={source} />
    </span>
  );
}

function ScoreSvg({ source }: Readonly<{ source: ScoreSource }>): ReactNode {
  if (source === "tmdb") {
    return (
      <svg viewBox="0 0 24 24" width="20" height="20" focusable="false">
        <rect x="2" y="2" width="20" height="20" rx="5" fill="#032541" />
        <rect x="5" y="7" width="8.5" height="3.2" rx="1.6" fill="#90cea1" />
        <circle cx="17" cy="8.6" r="1.9" fill="#01b4e4" />
        <circle cx="7.2" cy="15.4" r="1.9" fill="#90cea1" />
        <rect
          x="10.5"
          y="13.8"
          width="8.5"
          height="3.2"
          rx="1.6"
          fill="#01b4e4"
        />
      </svg>
    );
  }
  if (source === "imdb") {
    return (
      <svg viewBox="0 0 24 24" width="20" height="20" focusable="false">
        <rect x="2" y="3" width="20" height="18" rx="4.5" fill="#f5c518" />
        <path
          d="M12 6.6 13.7 10l3.8.5-2.75 2.7.65 3.8L12 15.2 8.6 17l.65-3.8-2.75-2.7 3.8-.5Z"
          fill="#121212"
        />
      </svg>
    );
  }
  if (source === "rt-fresh") {
    return (
      <svg viewBox="0 0 24 24" width="20" height="20" focusable="false">
        <circle cx="12" cy="13.5" r="7.5" fill="#fa320a" />
        <ellipse
          cx="9.5"
          cy="11.2"
          rx="2.1"
          ry="1.2"
          transform="rotate(-28 9.5 11.2)"
          fill="#ff8a73"
          opacity="0.7"
        />
        <path
          d="M12 7.2c-.6-2.4-2.5-3.3-4.2-2.7 1.2 1.2 1.7 2.4 1.8 3.4-1.3-.6-2.8-.4-3.8.6 1.8.4 3.4.3 4.7-.5.5 1.1 1.4 1.6 1.5 1.6s1-.5 1.5-1.6c1.3.8 2.9.9 4.7.5-1-1-2.5-1.2-3.8-.6.1-1 .6-2.2 1.8-3.4-1.7-.6-3.6.3-4.2 2.7Z"
          fill="#22c55e"
        />
      </svg>
    );
  }
  if (source === "rt-rotten") {
    return (
      <svg viewBox="0 0 24 24" width="20" height="20" focusable="false">
        <path
          d="M12 3.2 14.3 7.5 19 6.2 17 10.7 21 13.4 16.3 15 17.4 19.8 12.8 17.6 9.8 21.2 8.9 16.4 4 17 6.8 12.9 3.2 9.4 8 8.8 8.4 4Z"
          fill="#65a30d"
        />
        <circle cx="11.5" cy="12" r="2.2" fill="#bef264" opacity="0.65" />
      </svg>
    );
  }
  const fill =
    source === "metacritic-high"
      ? "#22c55e"
      : source === "metacritic-mid"
        ? "#eab308"
        : "#ef4444";
  const glyph = source === "metacritic-mid" ? "#111827" : "#ffffff";
  return (
    <svg viewBox="0 0 24 24" width="20" height="20" focusable="false">
      <rect x="2" y="2" width="20" height="20" rx="5" fill={fill} />
      <path
        d="M6.8 16.8V7.2h2.3l2.9 4.6 2.9-4.6h2.3v9.6h-2.2v-5.7l-2.3 3.6h-1.4L9 11.1v5.7Z"
        fill={glyph}
      />
    </svg>
  );
}
