import { useId, useState, type ReactNode } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ModalDialog } from "../../../components/modal-dialog.js";
import { kindOf } from "../../download-clients/components/download-client-kinds.js";
import { sizeText } from "../../indexers/components/release-format.js";
import type {
  Download,
  RemovalPlan,
  RemovalChoice,
} from "../api/download-schemas.js";
import { useRemovalPlan } from "../hooks/downloads-queries.js";
import { describeActionError, nameOf, seedingText } from "./download-format.js";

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
  onConfirm: (choice: RemovalChoice) => void;
  onCancel: () => void;
}>): ReactNode {
  const { client, job_name: jobName } = download;
  const plan = useRemovalPlan(accountId, download.id);
  const [deletes, setDeletes] = useState(false);
  const choice = deletes ? deletionOf(plan.data) : keepingOf(plan.data);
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
          <FilesChoice
            plan={plan.data}
            download={download}
            deletes={deletes}
            onChange={setDeletes}
          />
        </>
      )}
      <span className="row-actions">
        {choice === undefined ? null : (
          <button
            type="button"
            className={deletes ? "btn-danger" : "btn-primary"}
            aria-disabled={pending}
            onClick={() => {
              if (!pending) {
                onConfirm(choice);
              }
            }}
          >
            {pending
              ? "Working…"
              : choice.way === "pause"
                ? "Pause it there"
                : choice.way === "keep_files"
                  ? "Remove the job, keep its files"
                  : deleteLabel(plan.data?.deletion)}
          </button>
        )}
        <button type="button" className="btn-ghost" onClick={onCancel}>
          {choice === undefined ? "Close" : "Cancel"}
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
          The {client.kind === "qbittorrent" ? "torrent" : "job"} leaves{" "}
          {client.name}, and what is still missing does not come.
          {plan.deletion?.fingerprint === undefined
            ? " Bloom deletes no file."
            : null}
        </p>
        <p className="download-look">{placeText(plan, program)}</p>
        {client.kind === "qbittorrent" ? (
          <SeedingText plan={plan} download={download} />
        ) : null}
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

type Deletion = NonNullable<RemovalPlan["deletion"]>;

function keepingOf(plan: RemovalPlan | undefined): RemovalChoice | undefined {
  return plan?.way === "keep_files" || plan?.way === "pause"
    ? { way: plan.way }
    : undefined;
}

function deletionOf(plan: RemovalPlan | undefined): RemovalChoice | undefined {
  const fingerprint = plan?.deletion?.fingerprint;
  return plan?.way === "keep_files" && fingerprint !== undefined
    ? { way: "delete_files", fingerprint }
    : undefined;
}

function deleteLabel(deletion: Deletion | undefined): string {
  const files = countText(deletion?.count);
  return deletion?.trash === true
    ? `Move ${files} to the trash`
    : `Delete ${files}`;
}

function countText(count = 0): string {
  return count === 1 ? "1 file" : `${count.toLocaleString("en")} files`;
}

// To keep the files is the first choice, and the one that is made. The second one shows what
// would be gone.
function FilesChoice({
  plan,
  download,
  deletes,
  onChange,
}: Readonly<{
  plan: RemovalPlan;
  download: Download;
  deletes: boolean;
  onChange: (deletes: boolean) => void;
}>): ReactNode {
  const group = useId();
  const { deletion } = plan;
  if (plan.way !== "keep_files" || deletion === undefined) {
    return null;
  }
  if (deletion.fingerprint === undefined) {
    return <p>{deletionRefusalText(deletion, download)}</p>;
  }
  return (
    <>
      <fieldset className="field">
        <legend>What happens to its files?</legend>
        <label className="choice">
          <input
            type="radio"
            name={group}
            checked={!deletes}
            onChange={() => {
              onChange(false);
            }}
          />{" "}
          Keep them
        </label>
        <label className="choice">
          <input
            type="radio"
            name={group}
            checked={deletes}
            onChange={() => {
              onChange(true);
            }}
          />{" "}
          {deletion.trash === true
            ? "Move them to the trash too"
            : "Delete them too"}
          : {countText(deletion.count)}, {sizeText(deletion.size ?? 0)}
        </label>
      </fieldset>
      {deletes ? <DeletedFiles deletion={deletion} /> : null}
    </>
  );
}

function DeletedFiles({
  deletion,
}: Readonly<{ deletion: Deletion }>): ReactNode {
  const { files = [], count = 0 } = deletion;
  const more = count - files.length;
  return (
    <div role="group" aria-label="Files to delete">
      <p>
        They are gone for everybody who uses them, also for your media library,
        if it plays them from this folder.
      </p>
      {deletion.trash === true ? (
        <p>In the trash of the client, they still take space.</p>
      ) : null}
      <ul className="download-look">
        {files.map(({ path }, index) => (
          <li key={index}>{path === "" ? "A file without a name" : path}</li>
        ))}
      </ul>
      {more > 0 ? (
        <p>And {countText(more).replace("file", "more file")}.</p>
      ) : null}
    </div>
  );
}

function deletionRefusalText(
  { refusal }: Deletion,
  { client }: Download,
): string {
  const keep = "So Bloom can only keep them.";
  switch (refusal) {
    case "shared":
      return `Another torrent at ${client.name} has some of these files too. ${keep}`;
    case "crowded":
      return `More than 50 other torrents lie in the same folder at ${client.name}. ${keep}`;
    case "busy":
      return `${client.name} checks the files now. Until it is done, Bloom can only keep them.`;
    case "missing":
      return `${client.name} does not find the files now. A disk can be away. Bloom can only remove the torrent.`;
    case undefined:
    default:
      return `${client.name} does not say exactly which files these are. ${keep}`;
  }
}

// A private site can close the account of somebody who seeds too little.
function SeedingText({
  plan,
  download,
}: Readonly<{ plan: RemovalPlan; download: Download }>): ReactNode {
  const site = download.release.site_name;
  if (plan.seeding === undefined) {
    return <p>It is not seeded any more after that.</p>;
  }
  const { facts, isShort } = seedingText(plan.seeding, site);
  return (
    <>
      {isShort ? (
        <p>
          <span className="badge badge-warning">Not seeded enough yet</span>
        </p>
      ) : null}
      <p className="download-look">
        {facts} It is not seeded any more after the removal
        {isShort ? `, so look at the rules of ${site} first.` : "."}
      </p>
    </>
  );
}

function placeText(
  { folder, inside, deletion }: RemovalPlan,
  program: string,
): string {
  if (folder === undefined) {
    return `Its files stay where ${program} keeps what is not complete.`;
  }
  return inside === true
    ? `What it has of its files stays in ${folder}, in a folder with the name of the job.`
    : `Its files ${deletion?.fingerprint === undefined ? "stay" : "are"} in ${folder}.`;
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
