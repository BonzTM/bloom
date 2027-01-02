import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { KEEP_PLACE } from "../../../app/keep-place.js";
import { formatDuration } from "../../../components/charts/chart-data.js";
import { When } from "../../../components/when.js";
import { releaseKind } from "../../indexers/components/release-format.js";
import { kindOf } from "../../download-clients/components/download-client-kinds.js";
import type { Download } from "../api/download-schemas.js";
import type { DownloadAction } from "../hooks/downloads-queries.js";
import {
  canBeBlocked,
  canBeHandled,
  canBeRemoved,
  endText,
  filesFate,
  isMissing,
  nameOf,
  noRetryText,
  problemText,
  progressText,
  reasonText,
  removalText,
  stateOf,
  waitsBlocked,
} from "./download-format.js";

type Choose = (action: DownloadAction) => void;

// What Bloom sent. The texts come from sites and clients, and are only ever text here.
// Without room for the columns, each download is a block.
export function DownloadsTable({
  downloads,
  maySend,
  busy,
  onChoose,
  onRemove,
}: Readonly<{
  downloads: readonly Download[];
  maySend: boolean;
  busy: boolean;
  onChoose: Choose;
  onRemove: (download: Download) => void;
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
                  onRemove={onRemove}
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
    removalText(download),
  ];
  const isOpen =
    phase === "following" &&
    job !== undefined &&
    job.state !== "finished" &&
    job.state !== "failed" &&
    download.missing_since === undefined &&
    download.removed_at === undefined;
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
      {next === undefined || waitsBlocked(download) ? null : (
        <span className="row-detail">
          Next try <When at={next} />
        </span>
      )}
      <JobNotes download={download} />
      {download.handled_how === "paused" ? (
        <span className="row-detail">
          Bloom paused it{" "}
          <When at={download.handled_at ?? job?.seen_at ?? ""} past />. The job
          and its folder stay at {client.name}.
        </span>
      ) : download.handled_at !== undefined &&
        download.handled_how?.startsWith("files_") !== true ? (
        <span className="row-detail">
          {HANDLED[download.handled_how ?? ""] ?? "Handled"}{" "}
          <When at={download.handled_at} past />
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

const HANDLED: Readonly<Record<string, string>> = {
  retried: "Sent again",
  blocked: "Blocked",
};

// What a look at the client found besides the state.
function JobNotes({ download }: Readonly<{ download: Download }>): ReactNode {
  const { client, stalled, last_byte_at: byte, missing_since: gone } = download;
  if (download.removed_at !== undefined) {
    return (
      <span className="row-detail">
        Bloom removed it at {client.name} <When at={download.removed_at} past />
        {removedFilesText(download)}
      </span>
    );
  }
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

function removedFilesText(download: Download): string {
  const { client, job, files_unclear: unclear } = download;
  const how = filesFate(download);
  if (how === "files_deleted") {
    return ", with its files.";
  }
  if (how === "files_trashed") {
    return `, and its files are in the trash of ${client.name}. They still take space there.`;
  }
  if (unclear === true) {
    return `. Its files were to go too, but Bloom has not seen that they are gone. Look for them${job?.location === undefined ? "." : `: ${job.location}`}`;
  }
  if (how?.startsWith("files_") === true) {
    return "."; // A word of a newer version. It did something with them.
  }
  if (job?.state === "finished") {
    return ". Its files are still there.";
  }
  return job?.location === undefined
    ? ". Its files are still there, in its folder for what is not complete."
    : `. Its files are still there, in ${job.location}.`;
}

function Actions({
  download,
  maySend,
  busy,
  onChoose,
  onRemove,
}: Readonly<{
  download: Download;
  maySend: boolean;
  busy: boolean;
  onChoose: Choose;
  onRemove: (download: Download) => void;
}>): ReactNode {
  const { phase } = download;
  const button = (label: string, act: () => void) => (
    <button
      type="button"
      aria-disabled={busy}
      onClick={() => {
        if (!busy) {
          act();
        }
      }}
    >
      {label}
      <span className="visually-hidden"> {nameOf(download)}</span>
    </button>
  );
  const choose =
    (kind: "give-up" | "send-again" | "handled" | "retry" | "block") => () => {
      onChoose({ kind, download });
    };
  const unsent =
    phase === "waiting" || phase === "failed" || phase === "uncertain";
  const handled = canBeHandled(download);
  const removes = canBeRemoved(download);
  const blocks = canBeBlocked(download);
  if (!unsent && !handled && !removes && !blocks) {
    return download.blocked === true ? (
      <IsBlocked />
    ) : (
      <span className="row-detail">None</span>
    );
  }
  return (
    <>
      <span className="row-actions">
        {phase === "uncertain" && maySend && download.blocked !== true
          ? button("Send again", choose("send-again"))
          : null}
        {download.retry === "possible" && maySend
          ? button("Retry", choose("retry"))
          : null}
        {unsent ? button("Give up", choose("give-up")) : null}
        {handled ? button("Handled", choose("handled")) : null}
        {blocks ? button("Block…", choose("block")) : null}
        {removes
          ? button("Remove…", () => {
              onRemove(download);
            })
          : null}
      </span>
      {phase === "uncertain" && !maySend && download.blocked !== true ? (
        <span className="row-detail">{NEEDS_SEARCH}</span>
      ) : null}
      <NoRetry download={download} maySend={maySend} />
    </>
  );
}

const NEEDS_SEARCH =
  "To send it again, you need the permission to search for releases.";

function NoRetry({
  download,
  maySend,
}: Readonly<{ download: Download; maySend: boolean }>): ReactNode {
  const text =
    download.retry === "possible" && !maySend
      ? NEEDS_SEARCH
      : noRetryText(download);
  return (
    <>
      {text === undefined ? null : <span className="row-detail">{text}</span>}
      {download.blocked === true ? <IsBlocked /> : null}
    </>
  );
}

function IsBlocked(): ReactNode {
  return (
    <span className="row-detail">
      The release is blocked. See{" "}
      <Link {...KEEP_PLACE} to="?view=blocked">
        Blocked
      </Link>
      .
    </span>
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
