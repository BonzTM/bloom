import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { collectionPath } from "../api/collection-schemas.js";
import type { MetadataCollectionRef } from "../api/metadata-schemas.js";
import { backdropUrl } from "./poster.js";

// The collection a movie belongs to, as a band over the collection's art.
export function CollectionLink({
  collection,
}: Readonly<{ collection: MetadataCollectionRef | undefined }>): ReactNode {
  if (collection === undefined) {
    return null;
  }
  const backdrop = backdropUrl(collection.backdrop_path);
  return (
    <Link
      to={collectionPath(collection.id)}
      className={
        backdrop === undefined
          ? "collection-link"
          : "collection-link has-backdrop"
      }
      style={
        backdrop === undefined
          ? undefined
          : { backgroundImage: `url("${backdrop}")` }
      }
    >
      <span className="collection-link-label">Part of</span>{" "}
      <span className="collection-link-name">{collection.name}</span>
    </Link>
  );
}
