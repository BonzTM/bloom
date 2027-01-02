import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { ModalDialog } from "../../../components/modal-dialog.js";
import { accessDenial } from "../../../lib/api/errors.js";
import type { Release } from "../../indexers/api/release-schemas.js";
import type { DownloadTarget } from "../api/download-schemas.js";
import type { Sent, useSendRelease } from "../hooks/send-queries.js";
import type { useBlockFound } from "../hooks/blocked-queries.js";
import { BlockQuestion } from "./block-question.js";
import {
  canHaveArrived,
  describeBlockRefusal,
  describeSendRefusal,
  stateOf,
  viewOf,
} from "./download-format.js";

// What a person can do with one result: send it, or block it. A blocked one says so instead.
export function ReleaseActions({
  release,
  targets,
  send,
  block,
}: Readonly<{
  release: Release;
  targets: readonly DownloadTarget[];
  send: ReturnType<typeof useSendRelease>;
  block: ReturnType<typeof useBlockFound>;
}>): ReactNode {
  return (
    <>
      {release.blocked === true ? (
        <BlockedMark
          takesFocus={[
            block.variables?.id,
            send.variables?.release.id,
          ].includes(release.id)}
        />
      ) : (
        <span className="row-actions">
          <SendRelease release={release} targets={targets} send={send} />
          <BlockFound release={release} block={block} />
        </span>
      )}
      <SendOutcome release={release} send={send} />
      {block.variables?.id === release.id &&
      block.isError &&
      accessDenial(block.error) === undefined ? (
        <span role="alert" className="row-detail release-failed">
          {describeBlockRefusal(block.error)}
        </span>
      ) : null}
    </>
  );
}

// It takes the place of the buttons, and the focus when one of them had it.
function BlockedMark({
  takesFocus,
}: Readonly<{ takesFocus: boolean }>): ReactNode {
  const link = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    // A question that closes without its button gives the focus to the page.
    const { activeElement: now, body } = document;
    if (
      takesFocus &&
      (now === body || now === document.querySelector("main"))
    ) {
      link.current?.focus();
    }
  }, [takesFocus]);
  return (
    <Link to="/downloads?view=blocked" ref={link}>
      Blocked
    </Link>
  );
}

function BlockFound({
  release,
  block,
}: Readonly<{
  release: Release;
  block: ReturnType<typeof useBlockFound>;
}>): ReactNode {
  const [asks, setAsks] = useState(false);
  const close = (): void => {
    setAsks(false);
  };
  return (
    <>
      <button
        type="button"
        aria-disabled={block.isPending}
        onClick={() => {
          if (!block.isPending) {
            setAsks(true);
          }
        }}
      >
        Block…<span className="visually-hidden">: {release.title}</span>
      </button>
      {asks ? (
        <BlockQuestion
          name={release.title}
          more="You can still save its file."
          pending={block.isPending}
          onConfirm={() => {
            block.mutate(release, { onSettled: close });
          }}
          onCancel={close}
        />
      ) : null}
    </>
  );
}

// Sends one result. With one client that takes it, the button names the client and asks
// nothing. What came of it stays beside the button.
function SendRelease({
  release,
  targets,
  send,
}: Readonly<{
  release: Release;
  targets: readonly DownloadTarget[];
  send: ReturnType<typeof useSendRelease>;
}>): ReactNode {
  const [asks, setAsks] = useState(false);
  const fitting = targets.filter(
    ({ protocol }) => protocol === release.protocol,
  );
  const only = fitting.length === 1 ? fitting[0] : undefined;
  const mine = send.variables?.release.id === release.id;
  if (fitting.length === 0) {
    return <span className="row-detail">No client</span>;
  }
  const sendTo = (target: DownloadTarget): void => {
    setAsks(false);
    send.mutate({ release, target });
  };
  return (
    <>
      <button
        type="button"
        aria-disabled={send.isPending}
        onClick={() => {
          if (send.isPending) {
            return;
          }
          if (only === undefined) {
            setAsks(true);
          } else {
            sendTo(only);
          }
        }}
      >
        {mine && send.isPending
          ? "Sending…"
          : only === undefined
            ? "Send to…"
            : `Send to ${only.name}`}
        <span className="visually-hidden">: {release.title}</span>
      </button>
      {asks ? (
        <WhichClient
          release={release}
          targets={fitting}
          last={send.last[release.protocol]}
          onSend={sendTo}
          onCancel={() => {
            setAsks(false);
          }}
        />
      ) : null}
    </>
  );
}

// What came of the last send of this one.
function SendOutcome({
  release,
  send,
}: Readonly<{
  release: Release;
  send: ReturnType<typeof useSendRelease>;
}>): ReactNode {
  const mine = send.variables?.release.id === release.id;
  const sent = release.blocked === true ? undefined : send.sent[release.id];
  return (
    <>
      <span role="status">
        {sent === undefined ? null : <SentText {...sent} />}
      </span>
      {mine && send.isError && accessDenial(send.error) === undefined ? (
        <span role="alert" className="row-detail release-failed">
          {canHaveArrived(send.error) ? (
            <>
              No clear answer came, so it can be on its way. Look under{" "}
              <Link to="/downloads">Downloads</Link> before you send it again.
            </>
          ) : (
            describeSendRefusal(send.error, send.variables.target.name)
          )}
        </span>
      ) : null}
    </>
  );
}

function SentText({ download, isNew }: Sent): ReactNode {
  return (
    <span className="row-detail">
      {isNew
        ? `On its way to ${download.client.name}.`
        : `Already added for ${download.client.name}: ${stateOf(download).label}.`}{" "}
      <Link to={`/downloads?view=${viewOf(download)}`}>
        See it<span className="visually-hidden"> under Downloads</span>
      </Link>
    </span>
  );
}

function WhichClient({
  release,
  targets,
  last,
  onSend,
  onCancel,
}: Readonly<{
  release: Release;
  targets: readonly DownloadTarget[];
  last: string | undefined;
  onSend: (target: DownloadTarget) => void;
  onCancel: () => void;
}>): ReactNode {
  const name = useId();
  const [chosen, setChosen] = useState(
    () => targets.find(({ id }) => id === last) ?? targets[0],
  );
  return (
    <ModalDialog
      title="Send to which client?"
      closeLabel="Close"
      onClose={onCancel}
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (chosen !== undefined) {
            onSend(chosen);
          }
        }}
      >
        <p className="download-look">{release.title}</p>
        <fieldset className="field">
          <legend>Download client</legend>
          {targets.map((target) => (
            <label key={target.id} className="choice">
              <input
                type="radio"
                name={name}
                checked={target.id === chosen?.id}
                onChange={() => {
                  setChosen(target);
                }}
              />{" "}
              {target.name}
            </label>
          ))}
        </fieldset>
        <span className="row-actions">
          <button type="submit" className="btn-primary">
            Send
          </button>
          <button type="button" className="btn-ghost" onClick={onCancel}>
            Cancel
          </button>
        </span>
      </form>
    </ModalDialog>
  );
}

const KINDS = { newznab: "NZB files", torznab: "torrents" } as const;

// Says once, and not in each row, why some releases cannot be sent.
export function NoClientFor({
  releases,
  targets,
  mayAdd,
}: Readonly<{
  releases: readonly Release[];
  targets: readonly DownloadTarget[];
  mayAdd: boolean;
}>): ReactNode {
  const missing = (["newznab", "torznab"] as const).filter(
    (kind) =>
      releases.some(({ protocol }) => protocol === kind) &&
      !targets.some(({ protocol }) => protocol === kind),
  );
  return missing.length === 0 ? null : (
    <p>
      No download client takes {missing.map((kind) => KINDS[kind]).join(" or ")}
      . {mayAdd ? <Link to="/admin/download-clients">Add one</Link> : null}
    </p>
  );
}
