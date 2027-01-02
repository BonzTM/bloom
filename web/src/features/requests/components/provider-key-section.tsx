import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { FormFields, useSavingForm } from "../../../components/form-fields.js";
import { AsyncStatus } from "../../../components/async-status.js";
import { clearAnswer } from "../../../components/create-flow.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import type { MetadataKeyProvider } from "../api/requests-api.js";
import { metadataKeyRequestSchema } from "../api/requests-schemas.js";
import type {
  useMetadataKeyPresence,
  useRemoveMetadataKey,
  useSetMetadataKey,
} from "../hooks/requests-queries.js";
import { ConfirmControls } from "./confirm-controls.js";
import { ActionFailed, RetryButton } from "./list-states.js";
import { describeKeyError } from "./request-errors.js";

type KeySectionProps = Readonly<{
  presence: ReturnType<typeof useMetadataKeyPresence>;
  set: ReturnType<typeof useSetMetadataKey>;
  remove: ReturnType<typeof useRemoveMetadataKey>;
}>;

// The words that differ between providers. `noun` is "token" or "key";
// `name` names the stored secret, such as "TMDB token".
type KeyCopy = Readonly<{
  provider: MetadataKeyProvider;
  heading: string;
  // One line on what it is for, and what to know before entering it.
  purpose: string;
  intro: string;
  noun: string;
  name: string;
  label: string;
  required: string;
  // A refusal for a value that is plainly the wrong kind of key, if any.
  misfit: (value: string) => string | undefined;
}>;

const TMDB_COPY: KeyCopy = {
  provider: "tmdb",
  heading: "TMDB",
  purpose: "Finds titles. Searching and requests need it.",
  intro:
    "Copy the API Read Access Token from Settings, API on your TMDB account. The shorter v3 API key is not accepted. It is stored encrypted and never shown again.",
  noun: "token",
  name: "TMDB token",
  label: "API Read Access Token",
  required: "Enter the TMDB API Read Access Token.",
  // TMDB's v3 key is 32 hex characters; the v4 Read Access Token is a much
  // longer three-part token. Only the unmistakable v3 shape is refused here;
  // anything else is the server's call.
  misfit: (value) =>
    /^[0-9a-f]{32}$/i.test(value)
      ? "That is a v3 API key. Bloom needs the API Read Access Token from TMDB's API settings."
      : undefined,
};

const OMDB_COPY: KeyCopy = {
  provider: "omdb",
  heading: "OMDb",
  purpose: "Optional. Adds IMDb, Rotten Tomatoes, and Metacritic scores.",
  intro:
    "Bloom checks the key with OMDb, stores it encrypted, and never shows it again.",
  noun: "key",
  name: "OMDb key",
  label: "OMDb API key",
  required: "Enter the OMDb API key.",
  misfit: (value) =>
    /^[A-Za-z0-9]{8,64}$/.test(value)
      ? undefined
      : "An OMDb API key is 8 to 64 letters and digits.",
};

type ConnectionsProps = Readonly<{
  tmdb: KeySectionProps;
  omdb: KeySectionProps;
  // Which provider's form is open, if any.
  open: MetadataKeyProvider | undefined;
  onOpen: (provider: MetadataKeyProvider | undefined) => void;
}>;

// The outside services request pages depend on, one row each: what it is
// for, whether it is set up, and a button that opens the form.
export function Connections({
  tmdb,
  omdb,
  open,
  onOpen,
}: ConnectionsProps): ReactNode {
  return (
    <section aria-labelledby="connections-heading" className="card">
      <h2 id="connections-heading">Connections</h2>
      <ul className="connections">
        <ConnectionRow
          {...tmdb}
          copy={TMDB_COPY}
          open={open === "tmdb"}
          onOpen={onOpen}
        />
        <ConnectionRow
          {...omdb}
          copy={OMDB_COPY}
          open={open === "omdb"}
          onOpen={onOpen}
        />
      </ul>
    </section>
  );
}

// Stands above everything else while no token is stored: without one,
// nothing can be searched for or requested.
export function MissingTmdbToken({
  onAdd,
}: Readonly<{ onAdd: () => void }>): ReactNode {
  return (
    <div className="setup-callout">
      <p>
        <strong>Requests do not work yet.</strong> Bloom needs a TMDB token to
        find titles.
      </p>
      <button type="button" className="btn-primary" onClick={onAdd}>
        Add TMDB token
      </button>
    </div>
  );
}

function ConnectionRow({
  presence,
  set,
  remove,
  copy,
  open,
  onOpen,
}: KeySectionProps &
  Readonly<{
    copy: KeyCopy;
    open: boolean;
    onOpen: (provider: MetadataKeyProvider | undefined) => void;
  }>): ReactNode {
  const [saved, setSaved] = useState<"no" | "watched" | "elsewhere">("no");
  // Whether this form is the open one when a slow request ends. If another
  // form was opened meanwhile, the answer must not close it or take its focus.
  const openRef = useRef(open);
  useEffect(() => {
    openRef.current = open;
  }, [open]);
  const changeRef = useRef<HTMLButtonElement>(null);
  const noteRef = useRef<HTMLParagraphElement>(null);
  const configured = presence.data?.configured === true;
  useEffect(() => {
    if (saved === "watched") {
      noteRef.current?.focus();
    }
  }, [saved]);
  return (
    <li className="connection">
      <div className="connection-head">
        <div>
          <h3>{copy.heading}</h3>
          <p>{copy.purpose}</p>
        </div>
        <PresenceBadge presence={presence} copy={copy} />
        <button
          ref={changeRef}
          type="button"
          aria-expanded={open}
          onClick={() => {
            setSaved("no");
            clearAnswer(set);
            onOpen(open ? undefined : copy.provider);
          }}
        >
          {configured ? "Change" : "Add"}{" "}
          <span className="visually-hidden">the {copy.name}</span>
        </button>
      </div>
      {open ? (
        <div className="connection-form">
          <p>{copy.intro}</p>
          <KeyFields
            pending={set.isPending}
            serverError={set.error}
            configured={configured}
            copy={copy}
            onSubmit={(apiKey) => {
              set.setKey(
                { api_key: apiKey },
                {
                  onSuccess: () => {
                    setSaved(openRef.current ? "watched" : "elsewhere");
                    if (openRef.current) {
                      onOpen(undefined);
                    }
                  },
                },
              );
            }}
            onCancel={() => {
              onOpen(undefined);
              changeRef.current?.focus();
            }}
          />
          {configured ? (
            <ConfirmControls
              action="Remove"
              confirming="removing"
              subject={`the ${copy.name}`}
              busy={remove.isPending}
              busyLabel="Removing…"
              onConfirm={() => {
                remove.mutate(undefined, {
                  onSuccess: () => {
                    if (openRef.current) {
                      onOpen(undefined);
                      changeRef.current?.focus();
                    }
                  },
                });
              }}
            />
          ) : null}
        </div>
      ) : null}
      <ActionFailed summary={describeKeyError(remove.error, copy.provider)} />
      <p ref={noteRef} role="status" tabIndex={-1} className="create-note">
        {saved === "no" ? "" : `The ${copy.name} was saved.`}
      </p>
    </li>
  );
}

function PresenceBadge({
  presence,
  copy,
}: Readonly<{
  presence: ReturnType<typeof useMetadataKeyPresence>;
  copy: KeyCopy;
}>): ReactNode {
  if (presence.status === "pending") {
    return <AsyncStatus>Checking for a stored {copy.noun}…</AsyncStatus>;
  }
  if (presence.status === "error") {
    return (
      <div>
        <AsyncStatus kind="alert">
          Whether a {copy.noun} is stored could not be checked.
        </AsyncStatus>
        <RetryButton
          retrying={presence.isRefetching}
          onRetry={presence.refetch}
        />
      </div>
    );
  }
  const configured = presence.data.configured;
  const missing = copy.provider === "tmdb" ? "badge-warning" : "badge-neutral";
  return (
    <span className={`badge ${configured ? "badge-success" : missing}`}>
      {configured
        ? `${capitalize(copy.noun)} stored`
        : `No ${copy.noun} stored`}
    </span>
  );
}

// Uncontrolled: the browser holds the typed key until submit, and the form
// goes away after a success so the key does not stay on screen.
function KeyFields({
  pending,
  serverError,
  configured,
  copy,
  onSubmit,
  onCancel,
}: Readonly<{
  pending: boolean;
  serverError: unknown;
  configured: boolean;
  copy: KeyCopy;
  onSubmit: (apiKey: string) => void;
  onCancel: () => void;
}>): ReactNode {
  const formId = useId();
  const summaryRef = useRef<HTMLParagraphElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const saving = useSavingForm(pending);
  const [error, setError] = useState<string | undefined>(undefined);
  useEffect(() => {
    inputRef.current?.focus();
  }, []);
  const summary = describeKeyError(serverError, copy.provider);
  useEffect(() => {
    if (summary !== undefined) {
      summaryRef.current?.focus();
    }
  }, [summary]);

  function refuse(message: string): void {
    setError(message);
    inputRef.current?.focus();
  }

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const value = new FormData(event.currentTarget).get("api_key");
    const trimmed = typeof value === "string" ? value.trim() : "";
    const parsed = metadataKeyRequestSchema.safeParse({ api_key: trimmed });
    if (!parsed.success) {
      refuse(copy.required);
      return;
    }
    const misfit = copy.misfit(trimmed);
    if (misfit !== undefined) {
      refuse(misfit);
      return;
    }
    setError(undefined);
    saving.hold();
    onSubmit(parsed.data.api_key);
  }

  const id = `${formId}-api_key`;
  const summaryId = `${formId}-summary`;
  return (
    <form
      onSubmit={handleSubmit}
      aria-label={
        configured ? `Replace the ${copy.name}` : `Store the ${copy.name}`
      }
      noValidate
      aria-busy={pending}
      aria-describedby={summary === undefined ? undefined : summaryId}
    >
      {summary === undefined ? null : (
        <p id={summaryId} role="alert" tabIndex={-1} ref={summaryRef}>
          {summary}
        </p>
      )}
      {/* Each key has its own save, which also closes a form that was opened again. */}
      <FormFields locked={pending}>
        <div>
          <label htmlFor={id}>
            {configured ? `New ${copy.label}` : copy.label}
          </label>
          <input
            ref={inputRef}
            id={id}
            name="api_key"
            type="password"
            autoComplete="off"
            spellCheck={false}
            required
            aria-invalid={error !== undefined}
            aria-describedby={fieldErrorId(formId, "api_key")}
          />
          <FieldError formId={formId} field="api_key" message={error} />
        </div>
      </FormFields>
      <div className="form-actions">
        <button {...saving.submit} type="submit" className="btn-primary">
          {pending
            ? "Saving…"
            : configured
              ? `Replace ${copy.noun}`
              : `Store ${copy.noun}`}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
      <p role="status">{pending ? `Saving the ${copy.name}.` : ""}</p>
    </form>
  );
}

function capitalize(word: string): string {
  return word.charAt(0).toUpperCase() + word.slice(1);
}
