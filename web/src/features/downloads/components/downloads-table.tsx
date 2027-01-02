import type { ReactNode } from "react";
import { formatDuration } from "../../../components/charts/chart-data.js";
import { When } from "../../../components/when.js";
import { releaseKind } from "../../indexers/components/release-format.js";
import { kindOf } from "../../download-clients/components/download-client-kinds.js";
import type { Download } from "../api/download-schemas.js";
import type { DownloadAction } from "../hooks/downloads-queries.js";
import {
  canBeHandled,
  endText,
  isMissing,
  nameOf,
  problemText,
  progressText,
  reasonText,
  stateOf,
} from "./download-format.js";

type Choose = (action: DownloadAction) => void;

// What Bloom sent. The texts come from sites and clients, and are only ever text here.
// Without room for the columns, each download is a block.
export function DownloadsTable({
  downloads,
  maySend,
  busy,
  onChoose,
}: Readonly<{
  downloads: readonly Download[];
  maySend: boolean;
  busy: boolean;
  onChoose: Choose;
}>): ReactNode {
  return (
    <div
      className="table-scroll releases-box"
      role="region"
      aria-label="Downloads table"
      tabIndex={0}
    >
      <table className="releases">
        <caption>Downloads, the newest first</caption>
        <thead>
          <tr>
            <th scope="col">Title</th>
            <th scope="col">State</th>
            <th scope="col">Client</th>
            <th scope="col">Added</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        <tbody>
          {downloads.map((download) => (
            <tr key={download.id}>
              <th scope="row" className="release-title">
                {nameOf(download)}
                <Details download={download} />
              </th>
              <td data-label="State" className="download-state">
                <DownloadState download={download} />
              </td>
              <td data-label="Client">
                {download.client.name}
                <span className="row-detail">
                  {download.client.removed
                    ? "Removed from Bloom"
                    : download.category === ""
                      ? "No category"
                      : download.category}
                </span>
              </td>
              <td data-label="Added">
                <When at={download.created_at} past />
                {download.sent_by === undefined ? null : (
                  <span className="row-detail">by {download.sent_by}</span>
                )}
              </td>
              <td data-label="Actions" className="download-actions">
                <Actions
                  download={download}
                  maySend={maySend}
                  busy={busy}
                  onChoose={onChoose}
                />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function DownloadState({
  download,
}: Readonly<{ download: Download }>): ReactNode {
  const { phase, job, client, next_try_at: next } = download;
  const { label, tone } = stateOf(download);
  const lines = [
    progressText(download),
    reasonText(download),
    endText(download),
  ];
  const isOpen =
    phase === "following" &&
    job !== undefined &&
    job.state !== "finished" &&
    job.state !== "failed" &&
    download.missing_since === undefined;
  return (
    <>
      <span className={`badge badge-${tone}`}>{label}</span>
      {lines.map((line) =>
        line === undefined ? null : (
          <span key={line} className="row-detail">
            {line}
          </span>
        ),
      )}
      {next === undefined ? null : (
        <span className="row-detail">
          Next try <When at={next} />
        </span>
      )}
      <JobNotes download={download} />
      {download.handled_at !== undefined ? (
        <span className="row-detail">
          Handled <When at={download.handled_at} past />
        </span>
      ) : download.leftover === true ? (
        <span className="row-detail">
          Finished <When at={download.ended_at ?? download.created_at} past />,
          and nobody handled it.
        </span>
      ) : null}
      {isOpen ? (
        <span className="row-detail">
          {client.removed ? "Bloom asks no more about it. " : null}
          Last seen <When at={job.seen_at} past />
        </span>
      ) : null}
    </>
  );
}

// What a look at the client found besides the state.
function JobNotes({ download }: Readonly<{ download: Download }>): ReactNode {
  const { client, stalled, last_byte_at: byte, missing_since: gone } = download;
  if (gone !== undefined) {
    return (
      <span className="row-detail">
        {isMissing(download) ? (
          <>
            {client.name} does not have it any more since{" "}
            <When at={gone} past />. Somebody can have removed it there.
          </>
        ) : (
          `Not at ${client.name} any more.`
        )}
      </span>
    );
  }
  return stalled === true ? (
    <span className="row-detail">
      No new part for {formatDuration(download.idle_seconds ?? 0)}.{" "}
      {byte === undefined ? (
        "None came since Bloom follows it."
      ) : (
        <>
          The last one came <When at={byte} past />.
        </>
      )}
      {client.kind === "qbittorrent"
        ? " qBittorrent can be paused as a whole."
        : null}
    </span>
  ) : null;
}

function Actions({
  download,
  maySend,
  busy,
  onChoose,
}: Readonly<{
  download: Download;
  maySend: boolean;
  busy: boolean;
  onChoose: Choose;
}>): ReactNode {
  const { phase } = download;
  const button = (kind: DownloadAction["kind"], label: string) => (
    <button
      type="button"
      aria-disabled={busy}
      onClick={() => {
        if (!busy) {
          onChoose({ kind, download });
        }
      }}
    >
      {label}
      <span className="visually-hidden"> {nameOf(download)}</span>
    </button>
  );
  if (canBeHandled(download)) {
    return button("handled", "Handled");
  }
  if (phase !== "waiting" && phase !== "failed" && phase !== "uncertain") {
    return <span className="row-detail">None</span>;
  }
  return (
    <>
      <span className="row-actions">
        {phase === "uncertain" && maySend
          ? button("send-again", "Send again")
          : null}
        {button("give-up", "Give up")}
      </span>
      {phase === "uncertain" && !maySend ? (
        <span className="row-detail">
          To send it again, you need the permission to search for releases.
        </span>
      ) : null}
    </>
  );
}

// What helps to find it at the client or the site, closed until asked for.
function Details({ download }: Readonly<{ download: Download }>): ReactNode {
  const { release, client, job } = download;
  const facts: readonly (readonly [string, ReactNode])[] = [
    ["Release", release.name],
    ["Site", `${release.site_name}, ${releaseKind(release.protocol)}`],
    ["Client", `${client.name}, ${kindOf(client.kind).label}`],
    [
      client.kind === "qbittorrent"
        ? "Tag at the client"
        : "Name at the client",
      download.job_name,
    ],
    ["Folder at the client", job?.location],
    ["The client says", job?.client_state],
    ["Why the client gave up", job?.failure],
    [
      "Last answer of the client",
      job === undefined ? undefined : <When at={job.seen_at} past />,
    ],
    ["Problem", problemText(download)],
  ];
  return (
    <details className="download-more">
      <summary>
        Details<span className="visually-hidden"> of {nameOf(download)}</span>
      </summary>
      <dl className="facts">
        {facts.map(([label, value]) =>
          value === undefined ? null : (
            <div key={label}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ),
        )}
      </dl>
    </details>
  );
}
