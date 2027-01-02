import type { ReactNode } from "react";
import { ModalDialog } from "../../../components/modal-dialog.js";
import { When } from "../../../components/when.js";
import type { DownloadAction } from "../hooks/downloads-queries.js";
import { nameOf, reasonText } from "./download-format.js";

// Asks before something is done with an uncertain download: what Bloom knows, where to
// look, and what can happen.
export function UncertainQuestion({
  action,
  pending,
  onConfirm,
  onCancel,
}: Readonly<{
  action: DownloadAction;
  pending: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}>): ReactNode {
  const { kind, download } = action;
  const { client, release, job_name: jobName, sent_at: sent } = download;
  const again = kind === "send-again";
  return (
    <ModalDialog
      title={again ? "Send it again?" : "Give it up?"}
      closeLabel="Close"
      onClose={onCancel}
    >
      {nameOf(download) === release.name ? null : (
        <p className="download-look">
          <strong>{nameOf(download)}</strong>
        </p>
      )}
      <p>
        {sent === undefined ? null : (
          <>
            Bloom sent this to {client.name} <When at={sent} past />.{" "}
          </>
        )}
        {reasonText(download)}
      </p>
      <p className="download-look">
        Look in {client.name} for{" "}
        {client.kind === "qbittorrent"
          ? "a torrent with the tag"
          : "a job with the name"}{" "}
        <strong>{jobName}</strong>.{" "}
        {again
          ? "If it is there, this makes a second job, and the same files come twice."
          : "Giving up does not remove it there. If it shows up there within a day, Bloom follows it again."}
      </p>
      <span className="row-actions">
        <button
          type="button"
          className={again ? "btn-danger" : "btn-primary"}
          aria-disabled={pending}
          onClick={() => {
            if (!pending) {
              onConfirm();
            }
          }}
        >
          {pending ? "Working…" : again ? "Send again" : "Give up"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </span>
    </ModalDialog>
  );
}
