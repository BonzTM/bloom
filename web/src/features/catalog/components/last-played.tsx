import type { ReactNode } from "react";
import { When } from "../../../components/when.js";
import type { CatalogItem } from "../api/catalog-schemas.js";

export function LastPlayed({
  item,
}: Readonly<{ item: Pick<CatalogItem, "last_played_at"> }>): ReactNode {
  return item.last_played_at === undefined ? (
    "Never played"
  ) : (
    <>
      Last played <When at={item.last_played_at} />
    </>
  );
}
