import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { FormFields, useSavingForm } from "../../../components/form-fields.js";
import { ApiError } from "../../../lib/api/errors.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import {
  downloadClientKindSchema,
  type DownloadClient,
  type DownloadClientInput,
  type DownloadClientKind,
} from "../api/download-client-schemas.js";
import { useReadCategories } from "../hooks/download-clients-queries.js";
import { describeClientError } from "./download-client-errors.js";
import {
  firstClientError,
  readClientInput,
  serverFieldErrors,
  type ClientField,
  type ClientFieldErrors,
} from "./download-client-input.js";
import { choices, kindOf } from "./download-client-kinds.js";

type DownloadClientFormProps = Readonly<{
  accountId: string;
  // The client that is being changed, or nothing for a new one.
  client: DownloadClient | undefined;
  pending: boolean;
  serverError: unknown;
  onSubmit: (input: DownloadClientInput) => void;
  onCancel: () => void;
}>;

// The browser keeps what was typed, so a refused client loses nothing. The page mounts a
// new form each time, so a password does not stay on the screen.
export function DownloadClientForm({
  accountId,
  client,
  pending,
  serverError,
  onSubmit,
  onCancel,
}: DownloadClientFormProps): ReactNode {
  const formId = useId();
  const form = useRef<HTMLFormElement>(null);
  const summaryRef = useRef<HTMLDivElement>(null);
  const saving = useSavingForm(pending);
  const categories = useReadCategories(accountId, client);
  const [kind, setKind] = useState<DownloadClientKind | undefined>(
    client?.kind,
  );
  const [category, setCategory] = useState(client?.category ?? "");
  const [errors, setErrors] = useState<ClientFieldErrors>({});
  // What the last attempt to save said, before somebody asked for the categories.
  const [past, setPast] = useState<unknown>(null);
  const busy = pending || categories.isPending;
  const failure =
    categories.error ?? (serverError === past ? null : serverError);
  const summary = describeClientError(failure);
  const shown =
    failure instanceof ApiError
      ? { ...serverFieldErrors(failure.fields), ...errors }
      : errors;

  useEffect(() => {
    if (failure !== null) {
      summaryRef.current?.focus();
    }
  }, [failure]);

  // Returns nothing when something has to be corrected first.
  function read(nameNeeded = true): DownloadClientInput | undefined {
    const element = form.current;
    if (element === null || busy) {
      return undefined;
    }
    const { input, errors: found } = readClientInput(
      new FormData(element),
      client,
      nameNeeded,
    );
    setErrors(found);
    const first = firstClientError(found);
    if (first === undefined) {
      return input;
    }
    const field = element.elements.namedItem(first);
    if (field instanceof HTMLElement) {
      field.focus();
    }
    return undefined;
  }

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const input = read();
    if (input !== undefined) {
      categories.reset();
      saving.hold();
      onSubmit(input);
    }
  }

  function showCategories(): void {
    const input = read(false);
    if (input === undefined) {
      return;
    }
    setPast(serverError);
    categories.read({
      ...input,
      name: input.name || "New client",
      category: "",
    });
  }

  // They belong to the client at one address, with one login.
  const forgetCategories = (): void => {
    categories.reset();
  };

  const field = (name: ClientField) => ({
    id: `${formId}-${name}`,
    name,
    "aria-invalid": shown[name] !== undefined,
    "aria-describedby": `${fieldErrorId(formId, name)} ${formId}-${name}-hint`,
  });
  const after = (name: ClientField, hint?: string) => (
    <>
      <p id={`${formId}-${name}-hint`} className="field-hint">
        {hint}
      </p>
      <FieldError formId={formId} field={name} message={shown[name]} />
    </>
  );
  const about = kindOf(kind ?? "sabnzbd");
  const known =
    categories.data === undefined ? undefined : choices(categories.data);
  return (
    <form
      ref={form}
      onSubmit={handleSubmit}
      aria-label={
        client === undefined ? "Add a download client" : `Change ${client.name}`
      }
      noValidate
      aria-busy={busy}
    >
      {summary === undefined ? null : (
        <div role="alert" tabIndex={-1} ref={summaryRef}>
          <p>{summary}</p>
        </div>
      )}
      <FormFields locked={saving.isSaving}>
        <div>
          <label htmlFor={`${formId}-kind`}>Kind</label>
          <select
            {...field("kind")}
            value={kind ?? ""}
            onChange={(event) => {
              setKind(
                downloadClientKindSchema.safeParse(event.target.value).data,
              );
              forgetCategories();
            }}
          >
            <option value="">Choose a client</option>
            {downloadClientKindSchema.options.map((option) => (
              <option key={option} value={option}>
                {kindOf(option).label}
              </option>
            ))}
          </select>
          {after(
            "kind",
            kind === undefined
              ? undefined
              : `Bloom needs version ${about.oldest} or later.`,
          )}
        </div>
        <div>
          <label htmlFor={`${formId}-name`}>Name</label>
          <input
            {...field("name")}
            type="text"
            autoComplete="off"
            defaultValue={client?.name}
          />
          {after("name")}
        </div>
        <div>
          <label htmlFor={`${formId}-address`}>Address</label>
          <input
            {...field("address")}
            type="url"
            autoComplete="off"
            spellCheck={false}
            placeholder={about.address}
            defaultValue={client?.address}
            onChange={forgetCategories}
          />
          {after(
            "address",
            "As Bloom reaches it. It can be in your own network.",
          )}
        </div>
        {kind === undefined || about.userHint === undefined ? null : (
          <div>
            <label htmlFor={`${formId}-username`}>User</label>
            <input
              {...field("username")}
              type="text"
              autoComplete="off"
              spellCheck={false}
              defaultValue={client?.username}
              onChange={forgetCategories}
            />
            {after("username", about.userHint)}
          </div>
        )}
        <div>
          <label htmlFor={`${formId}-credential`}>{about.credential}</label>
          <input
            {...field("credential")}
            type="password"
            onChange={forgetCategories}
            autoComplete="off"
            spellCheck={false}
          />
          {after(
            "credential",
            client?.has_credential === true
              ? "One is stored. Leave this empty to keep it."
              : about.credentialHint,
          )}
        </div>
        {client?.has_credential === true ? (
          <div className="checkbox-field">
            <label htmlFor={`${formId}-remove_credential`}>
              <input
                id={`${formId}-remove_credential`}
                name="remove_credential"
                type="checkbox"
                onChange={forgetCategories}
              />{" "}
              Remove the stored one
            </label>
          </div>
        ) : null}
        <div>
          <label htmlFor={`${formId}-category`}>Category</label>
          {known === undefined ? (
            <input
              {...field("category")}
              type="text"
              autoComplete="off"
              value={category}
              onChange={(event) => {
                setCategory(event.target.value);
              }}
            />
          ) : (
            <select
              {...field("category")}
              value={category}
              onChange={(event) => {
                setCategory(event.target.value);
              }}
            >
              <option value="">No category</option>
              {[...new Set([...known, category])]
                .filter((name) => name !== "")
                .map((name) => (
                  <option key={name} value={name}>
                    {known.includes(name) ? name : `${name} (not there)`}
                  </option>
                ))}
            </select>
          )}
          {after(
            "category",
            "Where the client puts what Bloom gives it. Use one that is only for Bloom.",
          )}
          <span className="row-actions">
            <button type="button" aria-disabled={busy} onClick={showCategories}>
              {categories.isPending ? "Asking the client…" : "Show categories"}
            </button>
          </span>
        </div>
        <div>
          <label htmlFor={`${formId}-stalled_after_minutes`}>
            Stalled after (minutes)
          </label>
          <input
            {...field("stalled_after_minutes")}
            type="number"
            inputMode="numeric"
            min={15}
            max={10_080}
            step={1}
            defaultValue={client?.stalled_after_minutes ?? 60}
          />
          {after(
            "stalled_after_minutes",
            "Bloom shows a download as stalled when no part of it came for this time. From 15 minutes to 7 days, which are 10,080 minutes.",
          )}
        </div>
      </FormFields>
      <div className="form-actions">
        <button
          {...saving.submit}
          type="submit"
          className="btn-primary"
          aria-disabled={busy}
        >
          {pending ? "Checking the client…" : "Check and save"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
      <p role="status">
        {busy
          ? "Bloom signs in to the client. This can take 30 seconds."
          : known === undefined
            ? ""
            : known.length === 0
              ? "The client has no categories."
              : `The client has ${String(known.length)} ${known.length === 1 ? "category" : "categories"}. Choose one above.`}
      </p>
    </form>
  );
}
