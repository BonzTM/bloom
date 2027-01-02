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
import {
  indexerProtocolSchema,
  type IndexerSite,
  type IndexerSiteInput,
} from "../api/indexer-schemas.js";
import { describeSiteError } from "./indexer-errors.js";
import { protocolLabel } from "./indexer-format.js";
import {
  AllowHost,
  LimitFields,
  SiteFormEnd,
  siteFields,
} from "./site-fields.js";
import {
  firstSiteError,
  readSiteInput,
  serverFieldErrors,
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

  const { field, after } = siteFields(formId, shown);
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
        <LimitFields formId={formId} errors={shown} site={site} />
      </FormFields>
      <SiteFormEnd saving={saving} pending={pending} onCancel={onCancel} />
    </form>
  );
}
