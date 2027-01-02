import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { FormFields, useSavingForm } from "../../../components/form-fields.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import type {
  DefinitionSourceInput,
  DefinitionState,
} from "../api/indexer-schemas.js";
import {
  describeDefinitionError,
  fileProblem,
  readSourceInput,
  serverFileProblem,
  serverSourceErrors,
  type SourceErrors,
} from "./definition-input.js";

type FormProps<Input> = Readonly<{
  pending: boolean;
  serverError: unknown;
  onSubmit: (input: Input) => void;
  onCancel: () => void;
}>;

export function SourceForm({
  source,
  pending,
  serverError,
  onSubmit,
  onCancel,
}: FormProps<DefinitionSourceInput> &
  Readonly<{ source: DefinitionState["source"] }>): ReactNode {
  const formId = useId();
  const saving = useSavingForm(pending);
  const [isPublic, setIsPublic] = useState(source.is_default);
  const [errors, setErrors] = useState<SourceErrors>({});
  const answer = useAnswer(serverError);
  const shown = { ...serverSourceErrors(answer.error), ...errors };
  const own = source.is_default ? undefined : source;
  const described = (name: keyof SourceErrors) => ({
    id: `${formId}-${name}`,
    name,
    "aria-invalid": shown[name] !== undefined,
    "aria-describedby": `${fieldErrorId(formId, name)} ${formId}-${name}-hint`,
  });

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const result = readSourceInput(new FormData(event.currentTarget));
    if ("input" in result) {
      setErrors({});
      saving.hold();
      onSubmit(result.input);
      return;
    }
    setErrors(result.errors);
    focusField(
      event.currentTarget,
      result.errors.address === undefined ? "allowed_hosts" : "address",
    );
  }

  return (
    <form
      aria-label="Change the source"
      onSubmit={handleSubmit}
      onChange={() => {
        answer.forget();
        setErrors({});
      }}
      noValidate
      aria-busy={pending}
    >
      <FormProblem error={answer.error} />
      <FormFields locked={saving.isSaving}>
        <fieldset>
          <legend>Source</legend>
          {[true, false].map((choice) => (
            <label key={String(choice)} className="choice">
              <input
                type="radio"
                name="kind"
                value={choice ? "public" : "own"}
                checked={isPublic === choice}
                onChange={() => {
                  setIsPublic(choice);
                }}
              />{" "}
              {choice ? "The public source" : "Another address"}
            </label>
          ))}
        </fieldset>
        {isPublic ? null : (
          <>
            <div>
              <label htmlFor={`${formId}-address`}>Address</label>
              <input
                {...described("address")}
                type="url"
                autoComplete="off"
                spellCheck={false}
                placeholder="https://files.example.com/definitions.zip"
                defaultValue={own?.address}
              />
              <p id={`${formId}-address-hint`} className="field-hint">
                A .zip file with definitions, at most 16 MB. Bloom sends no
                password there.
              </p>
              <FieldError
                formId={formId}
                field="address"
                message={shown.address}
              />
            </div>
            <div>
              <label htmlFor={`${formId}-allowed_hosts`}>
                Other allowed hosts
              </label>
              <textarea
                {...described("allowed_hosts")}
                rows={3}
                spellCheck={false}
                defaultValue={own?.allowed_hosts.join("\n")}
              />
              <p id={`${formId}-allowed_hosts-hint`} className="field-hint">
                Some sources send Bloom to another host for the file. Enter one
                on each line.
              </p>
              <FieldError
                formId={formId}
                field="allowed_hosts"
                message={shown.allowed_hosts}
              />
            </div>
          </>
        )}
      </FormFields>
      <FormActions
        pending={pending}
        submit={saving.submit}
        label="Save and download"
        busyLabel="Saving…"
        onCancel={onCancel}
      />
    </form>
  );
}

export function UploadForm({
  pending,
  serverError,
  onSubmit,
  onCancel,
}: FormProps<File>): ReactNode {
  const formId = useId();
  const saving = useSavingForm(pending);
  const [problem, setProblem] = useState<string>();
  const answer = useAnswer(serverError);
  const shown = problem ?? serverFileProblem(answer.error);

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    // A form's FormData has only a copy of the file, and not every browser copies all.
    const input = event.currentTarget.elements.namedItem("file");
    const file = input instanceof HTMLInputElement ? input.files?.[0] : null;
    const wrong = fileProblem(file ?? undefined);
    setProblem(wrong);
    if (wrong === undefined && file) {
      saving.hold();
      onSubmit(file);
      return;
    }
    focusField(event.currentTarget, "file");
  }

  return (
    <form
      aria-label="Upload definitions"
      onSubmit={handleSubmit}
      onChange={() => {
        answer.forget();
        setProblem(undefined);
      }}
      noValidate
      aria-busy={pending}
    >
      <FormProblem error={answer.error} />
      <FormFields locked={saving.isSaving}>
        <div>
          <label htmlFor={`${formId}-file`}>File</label>
          <input
            id={`${formId}-file`}
            type="file"
            name="file"
            accept=".zip,application/zip"
            aria-invalid={shown !== undefined}
            aria-describedby={`${fieldErrorId(formId, "file")} ${formId}-file-hint`}
          />
          <p id={`${formId}-file-hint`} className="field-hint">
            A .zip file with definitions as .yml files, at most 16 MB. Bloom
            keeps it until you upload another one or save a source.
          </p>
          <FieldError formId={formId} field="file" message={shown} />
        </div>
      </FormFields>
      <FormActions
        pending={pending}
        submit={saving.submit}
        label="Upload"
        busyLabel="Uploading…"
        onCancel={onCancel}
      />
    </form>
  );
}

// What the server said belongs to what was sent. It goes away with the first change.
export function useAnswer(serverError: unknown) {
  const [forgotten, setForgotten] = useState<unknown>(null);
  return {
    error: serverError === forgotten ? null : serverError,
    forget: () => {
      setForgotten(serverError);
    },
  };
}

function FormProblem({ error }: Readonly<{ error: unknown }>): ReactNode {
  const ref = useRef<HTMLDivElement>(null);
  const summary = describeDefinitionError(error);
  useEffect(() => {
    if (error !== null) {
      ref.current?.focus();
    }
  }, [error]);
  return summary === undefined ? null : (
    <div role="alert" tabIndex={-1} ref={ref}>
      <p>{summary}</p>
    </div>
  );
}

function FormActions({
  pending,
  submit,
  label,
  busyLabel,
  onCancel,
}: Readonly<{
  pending: boolean;
  submit: ReturnType<typeof useSavingForm>["submit"];
  label: string;
  busyLabel: string;
  onCancel: () => void;
}>): ReactNode {
  return (
    <div className="form-actions">
      <button {...submit} type="submit" className="btn-primary">
        {pending ? busyLabel : label}
      </button>
      <button type="button" className="btn-ghost" onClick={onCancel}>
        Cancel
      </button>
    </div>
  );
}

function focusField(form: HTMLFormElement, name: string): void {
  const field = form.elements.namedItem(name);
  if (field instanceof HTMLElement) {
    field.focus();
  }
}
