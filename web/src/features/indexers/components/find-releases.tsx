import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { useSession } from "../../auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../../auth/permissions.js";
import { useModulesOn } from "../../modules/hooks/modules-queries.js";
import { findReleasesPath } from "./release-format.js";

// The way from a title page to the search, for somebody who may search while the module is
// on. It fills in the search and starts nothing.
export function FindReleases({
  kind,
  providerId,
  title,
}: Readonly<{
  kind: "movie" | "series";
  providerId: string;
  title: string;
}>): ReactNode {
  const granted = useSession().data?.permissions ?? [];
  const on = useModulesOn().includes("indexers");
  return on && hasPermission(granted, permissions.releasesSearch) ? (
    <Link className="btn" to={findReleasesPath(kind, providerId)}>
      Find releases<span className="visually-hidden"> of {title}</span>
    </Link>
  ) : null;
}
