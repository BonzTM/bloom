import {
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import { ApiError } from "../../../lib/api/errors.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import type { MediaServer } from "../api/media-servers-schemas.js";
import { helpTextSchema } from "../api/signup-help-schemas.js";
import {
  useSetSignupHelp,
  useSignupHelp,
} from "../hooks/signup-help-queries.js";

type SignupHelpSettingsProps = Readonly<{
  accountId: string;
  server: Pick<MediaServer, "id" | "name">;
}>;

// The text that people see after they signed up on one server.
export function SignupHelpSettings({
  accountId,
  server,
}: SignupHelpSettingsProps): ReactNode {
  const headingId = useId();
  return (
    <section aria-labelledby={headingId} className="card">
      <h4 id={headingId}>Signup help</h4>
      <OpenHelp accountId={accountId} server={server} />
    </section>
  );
}

function OpenHelp({ accountId, server }: SignupHelpSettingsProps): ReactNode {
  const help = useSignupHelp(accountId, server.id);
  if (help.data !== undefined) {
    return (
      <HelpForm
        accountId={accountId}
        server={server}
        current={help.data.text}
      />
    );
  }
  if (help.status === "pending") {
    return <AsyncStatus>Loading the signup help…</AsyncStatus>;
  }
  return (
    <>
      <AsyncStatus kind="alert">
        The signup help could not be loaded.
      </AsyncStatus>
      <button
        type="button"
        onClick={() => {
          void help.refetch();
        }}
      >
        Retry
      </button>
    </>
  );
}

function HelpForm({
  accountId,
  server,
  current,
}: SignupHelpSettingsProps & Readonly<{ current: string }>): ReactNode {
  const formId = useId();
  const input = useRef<HTMLTextAreaElement>(null);
  const [invalid, setInvalid] = useState<string | undefined>(undefined);
  const save = useSetSignupHelp(accountId, server.id);
  const hintId = `${formId}-hint`;
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (save.isPending) {
      return;
    }
    const parsed = helpTextSchema.safeParse(input.current?.value.trim() ?? "");
    setInvalid(parsed.error?.issues[0]?.message);
    if (parsed.success) {
      save.save(parsed.data);
    } else {
      save.reset();
      input.current?.focus();
    }
  }
  return (
    <form
      aria-label={`Signup help of ${server.name}`}
      aria-busy={save.isPending}
      noValidate
      onSubmit={handleSubmit}
    >
      {save.isError ? (
        <AsyncStatus kind="alert">{describeSaveError(save.error)}</AsyncStatus>
      ) : null}
      <div>
        <label htmlFor={`${formId}-text`}>Help text</label>
        <textarea
          ref={input}
          id={`${formId}-text`}
          rows={10}
          defaultValue={current}
          aria-invalid={invalid !== undefined}
          aria-describedby={`${hintId} ${fieldErrorId(formId, "text")}`}
        />
        <p id={hintId} className="field-hint">
          People see this after they sign up on {server.name}, and later under
          Sign-in help. An empty line starts a new paragraph. Start a line with
          - or 1. for a list. Write *emphasis*, **strong**, and
          [links](https://example.com). Leave it empty to show no help.
        </p>
        <FieldError formId={formId} field="text" message={invalid} />
      </div>
      <span className="row-actions">
        <button type="submit" className="btn-primary" disabled={save.isPending}>
          {save.isPending ? "Saving…" : "Save help"}
        </button>
      </span>
      <p role="status">{save.isSuccess ? "Signup help saved." : ""}</p>
    </form>
  );
}

function describeSaveError(error: unknown): string {
  if (error instanceof ApiError && error.status === 404) {
    return "That server was removed.";
  }
  if (error instanceof ApiError && error.status === 422) {
    return "The help text is too long or has characters that cannot be stored.";
  }
  return "The signup help could not be saved. Please try again.";
}
