import type { ReactNode } from "react";
import { When } from "../../../components/when.js";
import { useNow } from "../../../lib/react/use-now.js";
import { ConfirmControls } from "../../requests/components/confirm-controls.js";
import type { IndexerSite } from "../api/indexer-schemas.js";
import { describeCheck } from "./indexer-errors.js";
import { canTryAgain, needsReview, SiteUpdate } from "./site-update.js";
import { limitText, mediaText, protocolLabel } from "./indexer-format.js";

type SitesTableProps = Readonly<{
  sites: readonly IndexerSite[];
  // The site whose test or removal is under way, if any.
  testing: string | undefined;
  removing: string | undefined;
  switching: string | undefined;
  onEdit: (site: IndexerSite) => void;
  onTest: (site: IndexerSite) => void;
  onRemove: (site: IndexerSite) => void;
  onSwitch: (site: IndexerSite) => void;
  onReview: (site: IndexerSite) => void;
  onTryAgain: (site: IndexerSite) => void;
}>;

export function SitesTable({
  sites,
  testing,
  removing,
  switching,
  onEdit,
  onTest,
  onRemove,
  onSwitch,
  onReview,
  onTryAgain,
}: SitesTableProps): ReactNode {
  return (
    <div
      className="table-scroll indexers-table"
      role="region"
      aria-label="Indexers table"
      tabIndex={0}
    >
      <table>
        <caption>Indexers, ordered by name</caption>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Kind</th>
            <th scope="col">Has</th>
            <th scope="col">In 24 hours</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        <tbody>
          {sites.map((site) => (
            <tr key={site.id}>
              <th scope="row" className="site-cell">
                {site.name} <SiteBadge site={site} />
                <span className="row-detail">{site.address}</span>
                <SiteFailure site={site} />
                {site.definition?.update === undefined ? null : (
                  <SiteUpdate update={site.definition.update} />
                )}
                {site.has_api_key || site.definition !== undefined ? null : (
                  <span className="row-detail">Without an API key</span>
                )}
                {site.allowed_hosts.length === 0 ? null : (
                  <span className="row-detail">
                    Also allowed: {site.allowed_hosts.join(", ")}
                  </span>
                )}
              </th>
              <td>
                {site.definition === undefined
                  ? protocolLabel(site.protocol)
                  : "Torrents, from the list"}
              </td>
              <td>{mediaText(site)}</td>
              <td>
                {limitText(site.searches_per_day, "searches")}
                <span className="row-detail">
                  {limitText(site.fetches_per_day, "files")}
                </span>
              </td>
              <td>
                <span className="row-actions">
                  {needsReview(site) ? (
                    <button
                      type="button"
                      className="btn-primary"
                      onClick={() => {
                        onReview(site);
                      }}
                    >
                      Review{" "}
                      <span className="visually-hidden">
                        the newer definition of {site.name}
                      </span>
                    </button>
                  ) : null}
                  {canTryAgain(site) ? (
                    <button
                      type="button"
                      onClick={() => {
                        onTryAgain(site);
                      }}
                    >
                      Try again{" "}
                      <span className="visually-hidden">
                        the newer definition of {site.name}
                      </span>
                    </button>
                  ) : null}
                  <button
                    type="button"
                    onClick={() => {
                      onEdit(site);
                    }}
                  >
                    Edit <span className="visually-hidden">{site.name}</span>
                  </button>
                  {site.enabled &&
                  site.definition?.needs_newer_version !== true ? (
                    <button
                      type="button"
                      aria-disabled={testing !== undefined}
                      onClick={() => {
                        if (testing === undefined) {
                          onTest(site);
                        }
                      }}
                    >
                      {testing === site.id ? "Testing…" : "Test"}{" "}
                      <span className="visually-hidden">{site.name}</span>
                    </button>
                  ) : null}
                  <button
                    type="button"
                    aria-disabled={switching !== undefined}
                    onClick={() => {
                      if (switching === undefined) {
                        onSwitch(site);
                      }
                    }}
                  >
                    {site.enabled ? "Turn off" : "Turn on"}{" "}
                    <span className="visually-hidden">{site.name}</span>
                  </button>
                  <ConfirmControls
                    action="Remove"
                    confirming="removing"
                    subject={site.name}
                    busy={removing === site.id}
                    busyLabel="Removing…"
                    onConfirm={() => {
                      onRemove(site);
                    }}
                  />
                </span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Whether Bloom calls the site, and what came of the last call.
function SiteBadge({ site }: Readonly<{ site: IndexerSite }>): ReactNode {
  if (!site.enabled) {
    return <span className="badge badge-neutral">Off</span>;
  }
  if (site.definition?.needs_newer_version === true) {
    return (
      <span className="badge badge-neutral">
        Needs a newer version of Bloom
      </span>
    );
  }
  return site.failure === undefined ? (
    <span className="badge badge-success">Works</span>
  ) : (
    <span className="badge badge-danger">Does not work</span>
  );
}

function SiteFailure({ site }: Readonly<{ site: IndexerSite }>): ReactNode {
  const { enabled, failure } = site;
  const now = useNow();
  if (!enabled || failure === undefined) {
    return null;
  }
  return (
    <span className="row-detail">
      {describeCheck(failure)} First failure: <When at={failure.since} past />.{" "}
      {Date.parse(failure.wait_until) > now ? (
        <>
          Bloom waits, and tries again <When at={failure.wait_until} /> at the
          earliest.
        </>
      ) : (
        "Bloom tries again soon."
      )}
    </span>
  );
}
