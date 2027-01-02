import type { ReactNode } from "react";
import { ConfirmControls } from "../../requests/components/confirm-controls.js";
import type { IndexerSite } from "../api/indexer-schemas.js";
import { limitText, mediaText, protocolLabel } from "./indexer-format.js";

type SitesTableProps = Readonly<{
  sites: readonly IndexerSite[];
  // The site whose test or removal is under way, if any.
  testing: string | undefined;
  removing: string | undefined;
  onEdit: (site: IndexerSite) => void;
  onTest: (site: IndexerSite) => void;
  onRemove: (site: IndexerSite) => void;
}>;

export function SitesTable({
  sites,
  testing,
  removing,
  onEdit,
  onTest,
  onRemove,
}: SitesTableProps): ReactNode {
  return (
    <div
      className="table-scroll"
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
              <th scope="row">
                {site.name}
                <span className="row-detail">{site.address}</span>
                {site.has_api_key ? null : (
                  <span className="row-detail">Without an API key</span>
                )}
                {site.allowed_hosts.length === 0 ? null : (
                  <span className="row-detail">
                    Also allowed: {site.allowed_hosts.join(", ")}
                  </span>
                )}
              </th>
              <td>{protocolLabel(site.protocol)}</td>
              <td>{mediaText(site)}</td>
              <td>
                {limitText(site.searches_per_day, "searches")}
                <span className="row-detail">
                  {limitText(site.fetches_per_day, "files")}
                </span>
              </td>
              <td>
                <span className="row-actions">
                  <button
                    type="button"
                    onClick={() => {
                      onEdit(site);
                    }}
                  >
                    Edit <span className="visually-hidden">{site.name}</span>
                  </button>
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
