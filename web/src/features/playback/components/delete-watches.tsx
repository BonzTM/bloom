import { useEffect, useRef, useState, type ReactNode } from "react";
import { formatCount } from "../../../components/charts/chart-data.js";
import {
  MAX_WATCH_DELETIONS,
  type DeletedWatches,
} from "../api/playback-schemas.js";
import { useDeleteWatches } from "../hooks/playback-queries.js";

type DeleteProps = Readonly<{
  watchIds: readonly string[];
  // What stands before the button; "3 watches selected" without it.
  intro?: string;
  onDeleted: (result: DeletedWatches) => void;
}>;

function watchesText(count: number): string {
  return `${formatCount(count)} ${count === 1 ? "watch" : "watches"}`;
}

// Removes the chosen history rows. The first press says what will happen,
// the second does it. Nothing shows until a row is chosen, except the
// outcome of the last removal.
export function DeleteSelected({
  watchIds,
  intro,
  onDeleted,
}: DeleteProps): ReactNode {
  const [confirming, setConfirming] = useState(false);
  const [note, setNote] = useState("");
  const remove = useDeleteWatches();
  const confirm = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (confirming) {
      confirm.current?.focus();
    }
  }, [confirming]);
  const count = watchIds.length;
  const tooMany = count > MAX_WATCH_DELETIONS;

  function handleDelete(): void {
    remove.mutate(watchIds, {
      onSuccess: (result) => {
        setConfirming(false);
        setNote(outcome(result));
        onDeleted(result);
      },
    });
  }

  return (
    <>
      {count === 0 ? null : (
        <div
          className="delete-watches"
          role="group"
          aria-label="Selected watches"
        >
          {!confirming ? (
            <>
              <p>{intro ?? `${watchesText(count)} selected`}</p>
              <button
                type="button"
                className="btn-danger"
                disabled={tooMany}
                onClick={() => {
                  setNote("");
                  remove.reset();
                  setConfirming(true);
                }}
              >
                Delete
              </button>
              {tooMany ? (
                <p>At most {String(MAX_WATCH_DELETIONS)} at a time.</p>
              ) : null}
            </>
          ) : (
            <>
              <p>
                This removes {watchesText(count)} from history and statistics
                for good. A later import does not bring{" "}
                {count === 1 ? "it" : "them"} back.
              </p>
              <button
                ref={confirm}
                type="button"
                className="btn-danger"
                disabled={remove.isPending}
                onClick={handleDelete}
              >
                {remove.isPending
                  ? "Deleting…"
                  : `Delete ${watchesText(count)}`}
              </button>
              <button
                type="button"
                className="btn-ghost"
                onClick={() => {
                  setConfirming(false);
                }}
              >
                Cancel
              </button>
            </>
          )}
          {remove.isError ? (
            <p role="alert" className="field-error">
              The watches could not be deleted.
            </p>
          ) : null}
        </div>
      )}
      <p role="status" className="row-detail delete-watches-note">
        {note}
      </p>
    </>
  );
}

function outcome(result: DeletedWatches): string {
  const parts = [`${watchesText(result.deleted.length)} deleted.`];
  const active = result.still_active.length;
  if (active > 0) {
    parts.push(
      `${watchesText(active)} kept: still playing, or finished so recently that it may resume.`,
    );
  }
  if (result.not_found.length > 0) {
    parts.push(`${watchesText(result.not_found.length)} already gone.`);
  }
  return parts.join(" ");
}
