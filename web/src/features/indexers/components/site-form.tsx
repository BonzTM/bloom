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
  indexerProtocolSchema,
  type IndexerSite,
  type IndexerSiteInput,
} from "../api/indexer-schemas.js";
import { describeSiteError } from "./indexer-errors.js";
import { protocolLabel } from "./indexer-format.js";
import {
  firstSiteError,
  readSiteInput,
  serverFieldErrors,
  type SiteField,
  type SiteFieldErrors,
} from "./site-input.js";

type SiteFormProps = Readonly<{
  // The site that is being changed, or nothing for a new one.
  site: IndexerSite | undefined;
  pending: boolean;
  serverError: unknown;
  onSubmit: (input: IndexerSiteInput) => void;
  onCancel: () => void;
}>;

// The browser keeps what was typed, so a refused site loses nothing. The page mounts a
// new form each time, so an API key does not stay on the screen.
export function SiteForm({
  site,
  pending,
  serverError,
  onSubmit,
  onCancel,
}: SiteFormProps): ReactNode {
  const formId = useId();
  const form = useRef<HTMLFormElement>(null);
  const summaryRef = useRef<HTMLDivElement>(null);
  const saving = useSavingForm(pending);
  const [errors, setErrors] = useState<SiteFieldErrors>({});
  // The host in an answer belongs to the address that was sent.
  const [hasOtherAddress, setHasOtherAddress] = useState(false);
  const summary = describeSiteError(serverError);
  const shown =
    serverError instanceof ApiError
      ? { ...serverFieldErrors(serverError.fields), ...errors }
      : errors;

  useEffect(() => {
    if (serverError !== null) {
      summaryRef.current?.focus();
    }
  }, [serverError]);

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const result = readSiteInput(new FormData(event.currentTarget), site);
    if ("input" in result) {
      setErrors({});
      setHasOtherAddress(false);
      saving.hold();
      onSubmit(result.input);
      return;
    }
    setErrors(result.errors);
    const first = firstSiteError(result.errors);
    const field = first && event.currentTarget.elements.namedItem(first);
    if (field instanceof HTMLElement) {
      field.focus();
    }
  }

  const field = (name: SiteField) => ({
    id: `${formId}-${name}`,
    name,
    "aria-invalid": shown[name] !== undefined,
    "aria-describedby": `${fieldErrorId(formId, name)} ${formId}-${name}-hint`,
  });
  const after = (name: SiteField, hint?: string) => (
    <>
      <p id={`${formId}-${name}-hint`} className="field-hint">
        {hint}
      </p>
      <FieldError formId={formId} field={name} message={shown[name]} />
    </>
  );
  return (
    <form
      ref={form}
      onSubmit={handleSubmit}
      aria-label={site === undefined ? "Add a site" : `Change ${site.name}`}
      noValidate
      aria-busy={pending}
    >
      {summary === undefined ? null : (
        <div role="alert" tabIndex={-1} ref={summaryRef}>
          <p>{summary}</p>
        </div>
      )}
      {hasOtherAddress ? null : <AllowHost error={serverError} form={form} />}
      <FormFields locked={saving.isSaving}>
        <div>
          <label htmlFor={`${formId}-protocol`}>Kind</label>
          <select {...field("protocol")} defaultValue={site?.protocol ?? ""}>
            <option value="">Choose a kind</option>
            {indexerProtocolSchema.options.map((protocol) => (
              <option key={protocol} value={protocol}>
                {protocolLabel(protocol)}
              </option>
            ))}
          </select>
          {after("protocol")}
        </div>
        <div>
          <label htmlFor={`${formId}-name`}>Name</label>
          <input
            {...field("name")}
            type="text"
            autoComplete="off"
            defaultValue={site?.name}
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
            placeholder="https://indexer.example.com"
            defaultValue={site?.address}
            onChange={() => {
              setHasOtherAddress(true);
            }}
          />
          {after("address", "The address of the site or of its API.")}
        </div>
        <div>
          <label htmlFor={`${formId}-api_key`}>API key</label>
          <input
            {...field("api_key")}
            type="password"
            autoComplete="off"
            spellCheck={false}
          />
          {after(
            "api_key",
            site?.has_api_key === true
              ? "A key is stored. Leave this empty to keep it."
              : "From your account at the site. Leave it empty when the site needs none.",
          )}
        </div>
        {site?.has_api_key === true ? (
          <div className="checkbox-field">
            <label htmlFor={`${formId}-remove_key`}>
              <input
                id={`${formId}-remove_key`}
                name="remove_key"
                type="checkbox"
              />{" "}
              Remove the stored key
            </label>
          </div>
        ) : null}
        <div>
          <label htmlFor={`${formId}-searches_per_day`}>
            Searches in 24 hours
          </label>
          <input
            {...field("searches_per_day")}
            type="text"
            inputMode="numeric"
            autoComplete="off"
            defaultValue={site?.searches_per_day}
          />
          {after("searches_per_day", "Empty means no limit.")}
        </div>
        <div>
          <label htmlFor={`${formId}-fetches_per_day`}>
            Downloaded files in 24 hours
          </label>
          <input
            {...field("fetches_per_day")}
            type="text"
            inputMode="numeric"
            autoComplete="off"
            defaultValue={site?.fetches_per_day}
          />
          {after("fetches_per_day", "Empty means no limit.")}
        </div>
        <div>
          <label htmlFor={`${formId}-allowed_hosts`}>Other allowed hosts</label>
          <textarea
            {...field("allowed_hosts")}
            rows={3}
            spellCheck={false}
            defaultValue={site?.allowed_hosts.join("\n")}
          />
          {after(
            "allowed_hosts",
            "Some sites keep their files at another host. Enter one on each line. They never get the API key.",
          )}
        </div>
      </FormFields>
      <div className="form-actions">
        <button {...saving.submit} type="submit" className="btn-primary">
          {pending ? "Checking the site…" : "Check and save"}
        </button>
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
      <p role="status">
        {pending
          ? "Bloom asks the site and searches it once. This can take 30 seconds."
          : ""}
      </p>
    </form>
  );
}

// A site that leads to another host names it, so the operator need not copy it.
function AllowHost({
  error,
  form,
}: Readonly<{
  error: unknown;
  form: React.RefObject<HTMLFormElement | null>;
}>): ReactNode {
  const host =
    error instanceof ApiError && error.siteCheck?.reason === "host_not_allowed"
      ? error.siteCheck.host
      : undefined;
  if (host === undefined) {
    return null;
  }
  return (
    <span className="row-actions">
      <button
        type="button"
        onClick={() => {
          const hosts = form.current?.elements.namedItem("allowed_hosts");
          if (hosts instanceof HTMLTextAreaElement) {
            const lines = hosts.value.split("\n").map((line) => line.trim());
            hosts.value = [...new Set([...lines, host])]
              .filter((line) => line !== "")
              .join("\n");
            hosts.focus();
          }
        }}
      >
        Allow {host}
      </button>
    </span>
  );
}
