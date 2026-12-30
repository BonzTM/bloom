import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { AsyncStatus } from "../../../components/async-status.js";
import { ItemImage } from "../../playback/components/item-image.js";
import { LoadFailed, Pager } from "../../requests/components/list-states.js";
import type { CatalogItem } from "../api/catalog-schemas.js";
import { useItemChildren } from "../hooks/catalog-queries.js";
import { itemPath, playsLabel } from "./catalog-format.js";
import { LastPlayed } from "./last-played.js";

type ItemChildrenProps = Readonly<{
  accountId: string;
  item: CatalogItem;
}>;

// The seasons of a series or the episodes of a season, in order, each with
// how much it was watched. Other items have nothing below them to list.
export function ItemChildren({
  accountId,
  item,
}: ItemChildrenProps): ReactNode {
  if (item.item_type !== "Series" && item.item_type !== "Season") {
    return null;
  }
  const noun = item.item_type === "Series" ? "seasons" : "episodes";
  return (
    <section aria-labelledby="item-children-heading" className="card">
      <h2 id="item-children-heading">
        {item.item_type === "Series" ? "Seasons" : "Episodes"}
      </h2>
      <ChildList accountId={accountId} item={item} noun={noun} />
    </section>
  );
}

function ChildList({
  accountId,
  item,
  noun,
}: ItemChildrenProps & Readonly<{ noun: "seasons" | "episodes" }>): ReactNode {
  const query = useItemChildren(accountId, item.media_server_id, item.item_id);
  if (query.status === "pending") {
    return <AsyncStatus>Loading {noun}…</AsyncStatus>;
  }
  if (query.status === "error" && query.data === undefined) {
    return <LoadFailed noun={noun} onRetry={query.refetch} />;
  }
  const items = query.data.pages.flatMap((page) => page.items);
  if (items.length === 0) {
    return <p>The catalog has no {noun} for this yet.</p>;
  }
  return (
    <>
      <ul
        className={`child-list child-list-${noun}`}
        aria-label={noun === "seasons" ? "Seasons" : "Episodes"}
      >
        {items.map((child) => (
          <ChildRow key={child.item_id} child={child} />
        ))}
      </ul>
      <Pager
        noun={noun}
        hasMore={query.hasNextPage}
        loading={query.isFetchingNextPage}
        failed={query.isFetchNextPageError}
        onMore={query.fetchNextPage}
      />
    </>
  );
}

function ChildRow({ child }: Readonly<{ child: CatalogItem }>): ReactNode {
  const episode = child.item_type === "Episode";
  return (
    <li className="child-row">
      <Link
        to={itemPath(child.media_server_id, child.item_id)}
        className="child-link"
      >
        <ItemImage
          mediaServerId={child.media_server_id}
          itemId={child.item_id}
          title={child.name}
          shape={episode ? "wide" : "poster"}
        />
        <span className="child-body">
          <span className="tile-name">
            {episode && child.index_number !== undefined
              ? `${String(child.index_number)}. ${child.name}`
              : child.name}
          </span>
          <span className="tile-metric">{playsLabel(child.plays)}</span>
          <span className="tile-metric">
            <LastPlayed item={child} />
          </span>
        </span>
      </Link>
    </li>
  );
}
