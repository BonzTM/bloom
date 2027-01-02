import { useEffect, useRef, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { When } from "../../../components/when.js";
import { ApiError } from "../../../lib/api/errors.js";
import type { BackupSchedule } from "../api/system-schemas.js";
import {
  useBackupSchedule,
  useConfirmBackupDirectory,
} from "../hooks/system-queries.js";

// A code from a newer server gets the general sentence.
const FAILURES: Readonly<Record<string, string>> = {
  directory_missing: "The directory does not exist. Check the mount.",
  directory_not_writable:
    "Bloom may not write into the directory. Check its owner and its rights.",
  directory_full: "The directory is full.",
  last_file_missing:
    "The newest backup is not in the directory. The volume may not be mounted.",
  interrupted: "Bloom ended before the backup was complete.",
  too_old: "The last good backup is older than two days.",
  timed_out:
    "The backup was not complete after 50 minutes. The volume may not answer.",
};

export function backupFailureText(reason: string): string {
  return FAILURES[reason] ?? "The log of Bloom says why.";
}

const UNITS = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"] as const;

function formatSize(bytes: number): string {
  const step = Math.min(
    Math.floor(Math.log10(Math.max(bytes, 1)) / 3),
    UNITS.length - 1,
  );
  return new Intl.NumberFormat("en-US", {
    style: "unit",
    unit: UNITS[step] ?? "byte",
    maximumFractionDigits: 1,
  }).format(bytes / 1000 ** step);
}

type Confirm = ReturnType<typeof useConfirmBackupDirectory>;

function refusalText(error: Error): string {
  return error instanceof ApiError && error.status === 409
    ? "The state has changed since you opened this page, and nothing was confirmed. Look at it again."
    : "The directory could not be confirmed. Try again.";
}

export function BackupScheduleCard({
  accountId,
}: Readonly<{ accountId: string }>): ReactNode {
  const query = useBackupSchedule(accountId);
  const confirm = useConfirmBackupDirectory(accountId);
  const heading = useRef<HTMLHeadingElement>(null);
  const answered = confirm.isSuccess || confirm.isError;
  // The button that had the focus can be gone after the answer.
  useEffect(() => {
    if (answered) {
      heading.current?.focus();
    }
  }, [answered]);
  // The promise belongs to the failure that was confirmed. The next run can fail too.
  const waits =
    confirm.isSuccess &&
    query.data?.failure?.at !== undefined &&
    Date.parse(query.data.failure.at) ===
      Date.parse(confirm.variables.failed_at);
  return (
    <section aria-labelledby="daily-heading" className="card">
      <h2 id="daily-heading" ref={heading} tabIndex={-1}>
        Daily backup
      </h2>
      <p role="status">
        {waits
          ? "You confirmed the directory. Bloom writes a backup there within about a minute."
          : null}
      </p>
      {confirm.isError ? (
        <AsyncStatus kind="alert">{refusalText(confirm.error)}</AsyncStatus>
      ) : null}
      {query.isError ? (
        <AsyncStatus kind="alert">
          The state of the daily backup could not be loaded.
        </AsyncStatus>
      ) : null}
      {query.isPending ? <AsyncStatus>Loading…</AsyncStatus> : null}
      {query.data === undefined ? null : (
        <ScheduleState schedule={query.data} confirm={confirm} />
      )}
    </section>
  );
}

function ScheduleState({
  schedule,
  confirm,
}: Readonly<{ schedule: BackupSchedule; confirm: Confirm }>): ReactNode {
  if (!schedule.enabled) {
    return (
      <p>
        The daily backup is off. To turn it on, the operator sets{" "}
        <code>BLOOM_BACKUP_DIR</code> to a directory.
      </p>
    );
  }
  return (
    <>
      <p>
        Bloom writes one backup a day, and keeps the newest 14 that it wrote.
      </p>
      {schedule.started_at === undefined ? null : (
        <AsyncStatus>
          A backup is under way since <When at={schedule.started_at} past />.
        </AsyncStatus>
      )}
      <LastGood schedule={schedule} />
      <Failure schedule={schedule} confirm={confirm} />
      <Leftovers schedule={schedule} />
    </>
  );
}

function LastGood({
  schedule,
}: Readonly<{ schedule: BackupSchedule }>): ReactNode {
  if (schedule.last_good === undefined) {
    return <p>There is no backup yet.</p>;
  }
  return (
    <>
      <p>
        Last good backup: <When at={schedule.last_good.at} past />,{" "}
        {formatSize(schedule.last_good.bytes)}.
        {schedule.last_good.missing
          ? " Its file is not in the directory, so you cannot restore it from there."
          : null}
      </p>
      {schedule.overdue ? (
        <AsyncStatus kind="alert">
          The last good backup is older than two days.
        </AsyncStatus>
      ) : null}
    </>
  );
}

const LEFTOVERS: Readonly<Record<string, string>> = {
  directory_not_writable:
    "Bloom may not delete them. The storage may lock them, or their rights were changed.",
  timed_out: "The volume did not answer in time.",
};

// Old files that stay are no failure of the backup, but they fill the directory.
function Leftovers({
  schedule,
}: Readonly<{ schedule: BackupSchedule }>): ReactNode {
  const { leftover_files: files } = schedule;
  if (files === undefined) {
    return null;
  }
  return (
    <AsyncStatus>
      {files.count === 1
        ? "1 old file could not be removed."
        : `${String(files.count)} old files could not be removed.`}{" "}
      {LEFTOVERS[files.reason] ?? "The log of Bloom says why."} Bloom tries
      again after each backup.
    </AsyncStatus>
  );
}

function Failure({
  schedule,
  confirm,
}: Readonly<{ schedule: BackupSchedule; confirm: Confirm }>): ReactNode {
  const { failure, confirmation } = schedule;
  if (failure === undefined) {
    return null;
  }
  return (
    <>
      <AsyncStatus kind="alert">
        <strong>The last backup failed</strong>
        {failure.at === undefined ? null : (
          <>
            {" "}
            (<When at={failure.at} past />)
          </>
        )}
        . {backupFailureText(failure.reason)}
      </AsyncStatus>
      {confirmation !== undefined ? (
        <>
          <p>
            Bloom writes nothing there for now. Mount the volume again, and it
            goes on within an hour. If you moved or deleted the files on
            purpose, use the directory as it is. Bloom then forgets the missing
            files.
          </p>
          <p>
            <button
              type="button"
              disabled={confirm.isPending}
              onClick={() => {
                confirm.mutate(confirmation);
              }}
            >
              {confirm.isPending ? "Confirming…" : "Use this directory"}
            </button>
          </p>
        </>
      ) : (
        <p>
          {failure.retry_at === undefined ? (
            "Bloom tries again soon."
          ) : (
            <>
              Bloom tries again <When at={failure.retry_at} />.
            </>
          )}
        </p>
      )}
    </>
  );
}
