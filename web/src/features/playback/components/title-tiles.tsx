import { useId, type ReactNode } from "react";
import { Link } from "react-router-dom";
import {
  formatCount,
  formatDuration,
} from "../../../components/charts/chart-data.js";
import { useSession } from "../../auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../../auth/permissions.js";
import { itemPath } from "../../catalog/components/catalog-format.js";
import type { StatsTitle } from "../api/stats-schemas.js";
import { ItemImage } from "./item-image.js";

export type TitleMetric = "plays" | "unique_users" | "watch_seconds";

type TitleTilesProps = Readonly<{
  title: string;
  titles: readonly StatsTitle[];
  metric: TitleMetric;
}>;

// A ranked row of artwork tiles, the way Jellystat shows most-watched and
// most-popular titles. The figure carries the heading; each tile names the
// title and its figure for the chosen metric. A tile opens the title's library
// page for an account that may read it.
export function TitleTiles({
  title,
  titles,
  metric,
}: TitleTilesProps): ReactNode {
  const id = useId();
  const session = useSession();
  const canOpen = hasPermission(
    session.data?.permissions ?? [],
    permissions.statsReadAll,
  );
  return (
    <figure className="tile-figure" aria-labelledby={id}>
      <figcaption id={id}>{title}</figcaption>
      {titles.length === 0 ? (
        <p className="chart-empty">Nothing recorded in this window.</p>
      ) : (
        <ol className="tile-grid">
          {titles.map((item, index) => (
            <li key={`${item.media_server_id}/${item.key}`} className="tile">
              <span className="tile-rank" aria-hidden="true">
                {index + 1}
              </span>
              <TileBody item={item} metric={metric} canOpen={canOpen} />
            </li>
          ))}
        </ol>
      )}
    </figure>
  );
}

type TileBodyProps = Readonly<{
  item: StatsTitle;
  metric: TitleMetric;
  canOpen: boolean;
}>;

function TileBody({ item, metric, canOpen }: TileBodyProps): ReactNode {
  // A movie's key is its item id, so it has artwork even before the catalog
  // knows it. A series is keyed by name and needs the catalog's item.
  const artId = item.item_id ?? (item.kind === "movie" ? item.key : undefined);
  const body = (
    <>
      <ItemImage
        mediaServerId={item.media_server_id}
        itemId={artId}
        title={item.name}
        shape="poster"
      />
      <span className="tile-name">{item.name}</span>
      <span className="tile-metric">{metricLabel(item, metric)}</span>
    </>
  );
  if (!canOpen || item.item_id === undefined) {
    return body;
  }
  return (
    <Link
      to={itemPath(item.media_server_id, item.item_id)}
      className="poster-card"
    >
      {body}
    </Link>
  );
}

export function metricLabel(item: StatsTitle, metric: TitleMetric): string {
  switch (metric) {
    case "plays":
      return `${formatCount(item.plays)} ${item.plays === 1 ? "play" : "plays"}`;
    case "unique_users":
      return `${formatCount(item.unique_users)} ${item.unique_users === 1 ? "person" : "people"}`;
    case "watch_seconds":
      return formatDuration(item.watch_seconds);
  }
}
