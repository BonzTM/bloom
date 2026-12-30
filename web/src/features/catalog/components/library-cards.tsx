import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { When } from "../../../components/when.js";
import {
  formatCount,
  formatDuration,
} from "../../../components/charts/chart-data.js";
import type { CatalogLibrarySummary, Library } from "../api/catalog-schemas.js";
import {
  headlineTypes,
  libraryPath,
  totalPlays,
  totalWatchSeconds,
  typePlural,
} from "./catalog-format.js";
import { LibraryArt } from "./library-art.js";

type LibraryCardsProps = Readonly<{
  serverId: string;
  serverName: string;
  libraries: readonly Library[];
  summaries: readonly CatalogLibrarySummary[];
}>;

// One card per library on a server: what it holds, and how much it was
// watched in the window. A library the catalog has not walked yet shows
// with no counts rather than being hidden.
export function LibraryCards({
  serverId,
  serverName,
  libraries,
  summaries,
}: LibraryCardsProps): ReactNode {
  const byId = new Map(summaries.map((s) => [s.library_id, s]));
  return (
    <ul className="library-grid" aria-label={`Libraries on ${serverName}`}>
      {libraries.map((library) => {
        const summary = byId.get(library.id);
        const types = summary?.types ?? [];
        return (
          <li key={library.id} className="library-card">
            <LibraryArt
              serverId={serverId}
              libraryId={library.id}
              type={library.type}
            />
            <Link
              to={libraryPath(serverId, library.id)}
              className="library-card-name"
            >
              {library.name}
            </Link>
            <dl className="library-card-stats">
              {headlineTypes(types).map((type) => (
                <div key={type.item_type}>
                  <dt>{typePlural(type.item_type)}</dt>
                  <dd>{formatCount(type.items)}</dd>
                </div>
              ))}
              <div>
                <dt>Plays</dt>
                <dd>{formatCount(totalPlays(types))}</dd>
              </div>
              <div>
                <dt>Watch time</dt>
                <dd>{formatDuration(totalWatchSeconds(types))}</dd>
              </div>
              {summary === undefined || types.length === 0 ? null : (
                <>
                  <div>
                    <dt>Viewers</dt>
                    <dd>{formatCount(summary.unique_users)}</dd>
                  </div>
                  <div>
                    <dt>Last played</dt>
                    <dd>
                      {summary.last_played_at === undefined ? (
                        "Never"
                      ) : (
                        <When at={summary.last_played_at} />
                      )}
                    </dd>
                  </div>
                </>
              )}
            </dl>
            {types.length === 0 ? (
              <p className="row-detail">Not walked yet.</p>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}
