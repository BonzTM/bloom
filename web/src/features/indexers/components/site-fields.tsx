import type { ReactNode, RefObject } from "react";
import type { useSavingForm } from "../../../components/form-fields.js";
import { ApiError } from "../../../lib/api/errors.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import type { IndexerSite } from "../api/indexer-schemas.js";

type Errors = Readonly<Partial<Record<string, string>>>;

// What both forms for a site put around each field: its name for the browser and a screen
// reader, its hint, and what is wrong with it.
export function siteFields<Name extends string>(
  formId: string,
  errors: Readonly<Partial<Record<Name, string>>>,
) {
  return {
    field: (name: Name) => ({
      id: `${formId}-${name}`,
      name,
      "aria-invalid": errors[name] !== undefined,
      "aria-describedby": `${fieldErrorId(formId, name)} ${formId}-${name}-hint`,
    }),
    after: (name: Name, hint?: ReactNode) => (
      <>
        <p id={`${formId}-${name}-hint`} className="field-hint">
          {hint}
        </p>
        <FieldError formId={formId} field={name} message={errors[name]} />
      </>
    ),
  };
}

export function LimitFields({
  formId,
  errors,
  site,
}: Readonly<{
  formId: string;
  errors: Errors;
  site: IndexerSite | undefined;
}>): ReactNode {
  const { field, after } = siteFields(formId, errors);
  return (
    <>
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
    </>
  );
}

export function SiteFormEnd({
  saving,
  pending,
  onCancel,
}: Readonly<{
  saving: ReturnType<typeof useSavingForm>;
  pending: boolean;
  onCancel: () => void;
}>): ReactNode {
  return (
    <>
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
    </>
  );
}

// A site that leads to another host names it, so the operator need not copy it.
export function AllowHost({
  error,
  form,
}: Readonly<{
  error: unknown;
  form: RefObject<HTMLFormElement | null>;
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
