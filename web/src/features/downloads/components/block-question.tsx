import type { ReactNode } from "react";
import { ModalDialog } from "../../../components/modal-dialog.js";
import type { Download } from "../api/download-schemas.js";

// Asks before nobody can send a release any more.
export function BlockQuestion({
  name,
  more,
  pending,
  onConfirm,
  onCancel,
}: Readonly<{
  name: string;
  more: ReactNode;
  pending: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}>): ReactNode {
  return (
    <ModalDialog
      title="Block this release?"
      closeLabel="Close"
      onClose={onCancel}
    >
      <p className="download-look">
        <strong>{name}</strong>
      </p>
      <p>
        Bloom never sends this release again, until somebody unblocks it. {more}
      </p>
      <span className="row-actions">
        <button
          type="button"
          className="btn-danger"
          aria-disabled={pending}
          onClick={() => {
            if (!pending) {
              onConfirm();
            }
          }}
        >
          {pending ? "Working…" : "Block"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </span>
    </ModalDialog>
  );
}

// The server handles a failed, missing or removed one with the block. The first two have `retry`.
export function afterBlockText({
  client,
  retry,
  removed_at: removed,
  handled_at: handled,
}: Download): string {
  const handles =
    retry !== undefined || (removed !== undefined && handled === undefined);
  return `Nothing changes at ${client.name}.${
    handles
      ? " This download then counts as handled, and you find it under Ended."
      : ""
  }`;
}
