import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { ApiError } from "../../../lib/api/errors.js";
import { useSession } from "../../auth/hooks/auth-queries.js";
import { hasPermission, permissions } from "../../auth/permissions.js";
import {
  MAX_SESSION_MESSAGE_BYTES,
  sessionMessageSchema,
  type Watch,
} from "../api/playback-schemas.js";
import { useMessageWatch, useStopWatch } from "../hooks/playback-queries.js";
import { itemTitle } from "./watch-format.js";

// Stop and message act on the media server itself, so only an administrator
// of its settings sees them; reading statistics is not enough.
export function SessionControls({
  watch,
}: Readonly<{ watch: Watch }>): ReactNode {
  const session = useSession();
  if (
    session.data === undefined ||
    session.data === null ||
    !hasPermission(session.data.permissions, permissions.adminSettings)
  ) {
    return null;
  }
  return <Controls watch={watch} accountId={session.data.account.id} />;
}

type Panel = "closed" | "message" | "stop";

function Controls({
  watch,
  accountId,
}: Readonly<{ watch: Watch; accountId: string }>): ReactNode {
  const [panel, setPanel] = useState<Panel>("closed");
  const [note, setNote] = useState("");
  const stop = useStopWatch(accountId);
  const message = useMessageWatch();
  const messageButton = useRef<HTMLButtonElement>(null);
  const person = watch.username || watch.media_user_id;
  const busy = stop.isPending || message.isPending;
  const error = stop.error ?? message.error;

  function open(next: Panel): void {
    stop.reset();
    message.reset();
    setNote("");
    setPanel(next);
  }
  function finish(text: string): void {
    setPanel("closed");
    setNote(text);
  }
  function cancel(): void {
    open("closed");
    // The panel held the focus; without this it would fall to the page.
    requestAnimationFrame(() => messageButton.current?.focus());
  }

  return (
    <div className="session-controls">
      {panel === "closed" ? (
        <div className="form-actions">
          <button
            ref={messageButton}
            type="button"
            onClick={() => {
              open("message");
            }}
          >
            Message<span className="visually-hidden"> {person}</span>
          </button>
          <button
            type="button"
            className="btn-danger"
            onClick={() => {
              open("stop");
            }}
          >
            Stop
            <span className="visually-hidden">
              {" "}
              {itemTitle(watch)} for {person}
            </span>
          </button>
        </div>
      ) : panel === "stop" ? (
        <StopPanel
          watch={watch}
          busy={busy}
          onCancel={cancel}
          onConfirm={() => {
            stop.mutate(watch.id, {
              onSuccess: () => {
                finish("Stopping. The card goes once the server confirms it.");
              },
            });
          }}
        />
      ) : (
        <MessagePanel
          person={person}
          busy={busy}
          onCancel={cancel}
          onSend={(text) => {
            message.mutate(
              { watchId: watch.id, text },
              {
                onSuccess: () => {
                  finish("Message sent.");
                },
              },
            );
          }}
        />
      )}
      {error === null ? null : (
        <p role="alert" className="field-error">
          {commandProblem(error)}
        </p>
      )}
      <p role="status" className="row-detail">
        {note}
      </p>
    </div>
  );
}

function StopPanel({
  watch,
  busy,
  onCancel,
  onConfirm,
}: Readonly<{
  watch: Watch;
  busy: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}>): ReactNode {
  const confirm = useRef<HTMLButtonElement>(null);
  const id = useId();
  useEffect(() => {
    confirm.current?.focus();
  }, []);
  return (
    <div role="group" aria-labelledby={id}>
      <p id={id}>
        This ends {itemTitle(watch)} on {watch.device_name || watch.device_id}{" "}
        right away.
      </p>
      <div className="form-actions">
        <button
          ref={confirm}
          type="button"
          className="btn-danger"
          disabled={busy}
          onClick={onConfirm}
        >
          {busy ? "Stopping…" : "Stop the stream"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}

function MessagePanel({
  person,
  busy,
  onCancel,
  onSend,
}: Readonly<{
  person: string;
  busy: boolean;
  onCancel: () => void;
  onSend: (text: string) => void;
}>): ReactNode {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [problem, setProblem] = useState("");
  useEffect(() => {
    input.current?.focus();
  }, []);
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const text = sessionMessageSchema.safeParse(input.current?.value ?? "");
    setProblem(
      text.success
        ? ""
        : `Write a message of at most ${String(MAX_SESSION_MESSAGE_BYTES)} bytes.`,
    );
    if (text.success) {
      onSend(text.data);
    }
  }
  return (
    <form onSubmit={handleSubmit} noValidate>
      <label htmlFor={id}>Message to {person}</label>
      <input
        ref={input}
        id={id}
        maxLength={MAX_SESSION_MESSAGE_BYTES}
        autoComplete="off"
      />
      {problem === "" ? null : (
        <p role="alert" className="field-error">
          {problem}
        </p>
      )}
      <div className="form-actions">
        <button type="submit" className="btn-primary" disabled={busy}>
          {busy ? "Sending…" : "Send"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

const PROBLEMS: Readonly<Record<string, string>> = {
  session_ended: "This stream has already ended.",
  not_found: "This stream has already ended.",
  session_not_controllable:
    "This player does not take commands from the media server.",
  forbidden: "Your account may not control streams.",
  unauthorized: "Your account may not control streams.",
};

function commandProblem(error: Error): string {
  const code = error instanceof ApiError ? error.code : undefined;
  return (
    PROBLEMS[code ?? ""] ?? "The media server did not confirm the command."
  );
}
