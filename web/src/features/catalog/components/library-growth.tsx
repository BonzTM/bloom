import { useState, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { LineChart } from "../../../components/charts/line-chart.js";
import { formatDate } from "../../../lib/when.js";
import {
  browserTimeZone,
  WindowControl,
} from "../../playback/components/stats-controls.js";
import { ReportFailed } from "../../playback/components/stats-panels.js";
import {
  BUCKET_HEADINGS,
  bucketLabel,
  DEFAULT_WINDOW,
  windowParams,
} from "../../playback/components/stats-window.js";
import type { CatalogGrowth } from "../api/catalog-schemas.js";
import { useLibraryGrowth } from "../hooks/catalog-queries.js";

// How many movies and series the library had at the end of each day, and how
// many came and left. The days are those of the statistics pages.
export function LibraryGrowth({
  accountId,
  serverId,
  libraryId,
}: Readonly<{
  accountId: string;
  serverId: string;
  libraryId: string;
}>): ReactNode {
  const [window, setWindow] = useState(DEFAULT_WINDOW);
  const timeZone = browserTimeZone();
  const growth = useLibraryGrowth(accountId, serverId, libraryId, {
    ...windowParams(window),
    timeZone,
  });
  return (
    <section aria-labelledby="growth-heading" className="card">
      <h2 id="growth-heading">Growth</h2>
      <p className="section-intro">
        Movies and series, on the day when a catalog sync found the change. What
        the first sync of this library found is in the total and is no addition.
      </p>
      <div className="filter stats-controls">
        <WindowControl window={window} onWindowChange={setWindow} />
        <span className="row-detail">Days in {timeZone}.</span>
      </div>
      {growth.status === "pending" ? (
        <AsyncStatus>Loading growth…</AsyncStatus>
      ) : growth.status === "error" ? (
        <ReportFailed what="Growth" onRetry={growth.refetch} />
      ) : (
        <GrowthCharts growth={growth.data} />
      )}
    </section>
  );
}

function GrowthCharts({
  growth,
}: Readonly<{ growth: CatalogGrowth }>): ReactNode {
  const { bucket } = growth.window;
  const series = (key: "total" | "added" | "removed") =>
    growth.items.flatMap((item) => {
      const value = item[key];
      return value === null
        ? []
        : [{ label: bucketLabel(item.date, bucket), value }];
    });
  const charts = [
    [`Titles at the end of each ${bucket}`, "Titles", series("total")],
    [`Titles added per ${bucket}`, "Added", series("added")],
    [`Titles removed per ${bucket}`, "Removed", series("removed")],
  ] as const;
  return (
    <>
      <UnrecordedDays growth={growth} />
      <div className="chart-grid">
        {charts.map(([title, heading, points]) => (
          <LineChart
            key={heading}
            title={title}
            labelHeading={BUCKET_HEADINGS[bucket]}
            valueHeading={heading}
            points={points}
          />
        ))}
      </div>
    </>
  );
}

// A week or month that contains the start of the record has a total, so the note
// depends on the chosen days and not on a missing total. An excluded library has
// no days at all.
function UnrecordedDays({
  growth,
}: Readonly<{ growth: CatalogGrowth }>): ReactNode {
  const { recorded_from: recordedFrom, window, items } = growth;
  if (items.length === 0) {
    return null;
  }
  if (recordedFrom === null) {
    return (
      <p role="note">
        Totals start when the next catalog sync of this library completes. Until
        then, this shows additions only.
      </p>
    );
  }
  if (Date.parse(window.start) >= Date.parse(recordedFrom)) {
    return null;
  }
  return (
    <p role="note">
      Bloom has recorded this library since {formatDate(recordedFrom)}. Earlier
      days show additions only.
    </p>
  );
}
