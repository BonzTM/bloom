import type { ReactNode } from "react";
import { When } from "../../../components/when.js";
import type { Release } from "../api/release-schemas.js";
import type { useSaveRelease } from "../hooks/release-queries.js";
import { SaveRelease } from "./save-release.js";
import { releaseKind, sizeText } from "./release-format.js";

// What the sites list. Each text comes from a site, and is only ever text here. Without room
// for the columns, each release is a block.
export function ReleasesTable({
  releases,
  save,
  send,
}: Readonly<{
  releases: readonly Release[];
  save: ReturnType<typeof useSaveRelease>;
  // What sends one to a download client, for somebody who may.
  send?: ((release: Release) => ReactNode) | undefined;
}>): ReactNode {
  return (
    <div
      className="table-scroll releases-box"
      role="region"
      aria-label="Releases table"
      tabIndex={0}
    >
      <table className="releases">
        <caption>Releases, the newest first</caption>
        <thead>
          <tr>
            <th scope="col">Title</th>
            <th scope="col">Site</th>
            <th scope="col">Size</th>
            <th scope="col">Listed</th>
            <th scope="col">Seeders</th>
            {send === undefined ? null : <th scope="col">Send</th>}
            <th scope="col">File</th>
          </tr>
        </thead>
        <tbody>
          {releases.map((release) => (
            <tr key={release.id}>
              <th scope="row" className="release-title">
                {release.title}
              </th>
              <td data-label="Site">
                {release.site_name}
                <span className="row-detail">
                  {releaseKind(release.protocol)}
                </span>
              </td>
              <td data-label="Size" className="release-number">
                {sizeText(release.size) || "Not known"}
              </td>
              <td data-label="Listed">
                {release.published_at === undefined ? (
                  "Not known"
                ) : (
                  <When at={release.published_at} past />
                )}
              </td>
              <td data-label="Seeders" className="release-number">
                {release.protocol === "newznab"
                  ? "–"
                  : (release.seeders?.toLocaleString("en") ?? "Not known")}
              </td>
              {send === undefined ? null : (
                <td data-label="Send" className="release-file">
                  {send(release)}
                </td>
              )}
              <td data-label="File" className="release-file">
                <SaveRelease release={release} save={save} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
