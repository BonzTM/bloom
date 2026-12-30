import type { ReactNode } from "react";

// TMDB's terms ask for this credit wherever its streaming data shows.
export function JustWatchCredit(): ReactNode {
  return (
    <p className="field-hint">
      Streaming data by{" "}
      <a
        href="https://www.justwatch.com"
        target="_blank"
        rel="noopener noreferrer"
      >
        JustWatch
      </a>
      .
    </p>
  );
}
