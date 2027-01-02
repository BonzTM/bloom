import type { ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ModalDialog } from "../../../components/modal-dialog.js";
import { kindOf } from "../../download-clients/components/download-client-kinds.js";
import { sizeText } from "../../indexers/components/release-format.js";
import type {
  Download,
  RemovalPlan,
  RemovalWay,
} from "../api/download-schemas.js";
import { useRemovalPlan } from "../hooks/downloads-queries.js";
import { describeActionError, nameOf } from "./download-format.js";

// Asks the client what a removal would mean, and then the person. Nothing is deleted.
export function RemoveQuestion({
  accountId,
  download,
  pending,
  onConfirm,
  onCancel,
}: Readonly<{
  accountId: string;
  download: Download;
  pending: boolean;
  onConfirm: (way: RemovalWay) => void;
  onCancel: () => void;
}>): ReactNode {
  const { client, job_name: jobName } = download;
  const plan = useRemovalPlan(accountId, download.id);
  const way = plan.data?.way;
  return (
    <ModalDialog
      title="Remove this download?"
      closeLabel="Close"
      onClose={onCancel}
    >
      <p className="download-look">
        <strong>{nameOf(download)}</strong>
      </p>
      <p className="download-look">
        At {client.name}: {jobName}
      </p>
      {plan.isPending ? (
        <AsyncStatus>Asking {client.name}…</AsyncStatus>
      ) : plan.isError ? (
        <p role="alert">{describeActionError(plan.error, download)}</p>
      ) : (
        <>
          {plan.data.size === undefined ? null : (
            <p>Size: {sizeText(plan.data.size)}</p>
          )}
          <PlanText plan={plan.data} download={download} />
        </>
      )}
      <span className="row-actions">
        {way === undefined ? null : (
          <button
            type="button"
            className="btn-primary"
            aria-disabled={pending}
            onClick={() => {
              if (!pending) {
                onConfirm(way);
              }
            }}
          >
            {pending
              ? "Working…"
              : way === "pause"
                ? "Pause it there"
                : "Remove the job, keep its files"}
          </button>
        )}
        <button type="button" className="btn-ghost" onClick={onCancel}>
          {way === undefined ? "Close" : "Cancel"}
        </button>
      </span>
    </ModalDialog>
  );
}

function PlanText({
  plan,
  download,
}: Readonly<{ plan: RemovalPlan; download: Download }>): ReactNode {
  const { client } = download;
  const program = kindOf(client.kind).label;
  const folder = plan.folder ?? "its folder";
  if (plan.way === "keep_files") {
    return (
      <>
        <p>
          The job leaves {client.name}, and what is still missing does not come.
          Bloom deletes no file.
        </p>
        <p className="download-look">{placeText(plan, program)}</p>
      </>
    );
  }
  if (plan.way === "pause") {
    return (
      <>
        <p className="download-look">
          {program} would delete what it has of this job, in {folder}. So Bloom
          does not remove it.
        </p>
        <p>
          Bloom can pause it there and stop following it. The job and its folder
          stay. When somebody resumes it within a day, Bloom follows it again.
        </p>
      </>
    );
  }
  return <p className="download-look">{refusalText(plan, program, folder)}</p>;
}

function placeText({ folder, inside }: RemovalPlan, program: string): string {
  if (folder === undefined) {
    return `Its files stay where ${program} keeps what is not complete.`;
  }
  return inside === true
    ? `What it has of its files stays in ${folder}, in a folder with the name of the job.`
    : `Its files stay in ${folder}.`;
}

function refusalText(
  { refusal }: RemovalPlan,
  program: string,
  folder: string,
): string {
  switch (refusal) {
    case "deletes_folder":
      return `${program} can delete the whole folder with this job, also files of others in it: ${folder}. Bloom never does that. Look at the folder first, and remove the job in ${program}.`;
    case "busy":
      return `${program} checks, unpacks, or moves its files now. Wait until it is done, and try again.`;
    case undefined:
    default:
      return "Bloom cannot remove this job. Remove it at the client.";
  }
}
