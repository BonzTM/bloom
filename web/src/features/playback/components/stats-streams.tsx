import type { ReactNode } from "react";
import { formatCount } from "../../../components/charts/chart-data.js";
import { LineChart } from "../../../components/charts/line-chart.js";
import { itemPath } from "../../catalog/components/catalog-format.js";
import type {
  StatsBreakdown,
  StatsConcurrency,
  StatsTitle,
  StatsWindow,
} from "../api/stats-schemas.js";
import { activityHref } from "./activity-filter-url.js";
import { RankedList } from "./ranked-list.js";
import { BUCKET_HEADINGS, bucketLabel } from "./stats-window.js";
import { transcodeReasonText } from "./transcode-reasons.js";

function playsText(plays: number): string {
  return `${formatCount(plays)} ${plays === 1 ? "play" : "plays"}`;
}

// Why streams were transcoded. With a history to open, each reason leads to
// the watches behind its number.
export function TranscodeReasons({
  reasons,
  history,
}: Readonly<{
  reasons: readonly StatsBreakdown[];
  history?: Readonly<{
    window: StatsWindow;
    libraryId?: string | undefined;
    mediaUserId?: string;
  }>;
}>): ReactNode {
  return (
    <RankedList
      title="Why streams are transcoded"
      rows={reasons.map((reason) => ({
        key: reason.name,
        name: transcodeReasonText(reason.name),
        value: reason.plays,
        text: playsText(reason.plays),
        to:
          history === undefined
            ? undefined
            : activityHref({
                transcodeReason: reason.name,
                startedAfter: history.window.start,
                startedBefore: history.window.end,
                ...(history.window.media_server_id === ""
                  ? {}
                  : { mediaServerId: history.window.media_server_id }),
                ...(history.libraryId === undefined
                  ? {}
                  : { libraryId: history.libraryId }),
                ...(history.mediaUserId === undefined
                  ? {}
                  : { mediaUserId: history.mediaUserId }),
              }),
      }))}
    />
  );
}

// Tracks have no poster of their own, so music is a list and not tiles; a
// library without music shows nothing at all. A track the catalog does not
// know has no page to open.
export function MusicList({
  titles,
  linked,
}: Readonly<{
  titles: readonly StatsTitle[];
  linked: boolean;
}>): ReactNode {
  const tracks = titles.filter((title) => title.kind === "music");
  if (tracks.length === 0) {
    return null;
  }
  return (
    <RankedList
      title="Most played music"
      rows={tracks.map((track) => ({
        key: `${track.media_server_id}/${track.key}`,
        name: track.name || track.key,
        value: track.plays,
        text: playsText(track.plays),
        to:
          linked && track.item_id !== undefined
            ? itemPath(track.media_server_id, track.item_id)
            : undefined,
      }))}
    />
  );
}

export function ConcurrencyChart({
  report,
}: Readonly<{ report: StatsConcurrency }>): ReactNode {
  const bucket = report.window.bucket;
  const missing = report.unmeasured_plays;
  return (
    <>
      <LineChart
        title={`Most streams at once per ${bucket}`}
        labelHeading={BUCKET_HEADINGS[bucket]}
        valueHeading="Streams"
        points={report.items.map((item) => ({
          label: bucketLabel(item.date, bucket),
          value: item.peak,
        }))}
      />
      {missing === 0 ? null : (
        <p className="row-detail">
          {formatCount(missing)} {missing === 1 ? "watch" : "watches"} in this
          window, such as imported history, {missing === 1 ? "has" : "have"} no
          recorded playing times and {missing === 1 ? "is" : "are"} missing from
          this chart.
        </p>
      )}
    </>
  );
}
