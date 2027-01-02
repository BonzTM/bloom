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
import type {
  IndexerSite,
  IndexerSiteInput,
  SiteFormFields,
} from "../api/indexer-schemas.js";
import { useAnswer } from "./definition-forms.js";
import {
  definitionSiteServerErrors,
  readDefinitionSiteInput,
  type DefinitionSiteErrors,
} from "./definition-site-input.js";
import { asksToConfirmLogin, describeSiteError } from "./indexer-errors.js";
import {
  codeOfApp,
  PICTURE_ANSWER,
  pictureOf,
  PictureQuestion,
  wantsNewPicture,
} from "./picture-question.js";
import { SettingFields } from "./setting-fields.js";
import {
  AllowHost,
  LimitFields,
  SiteFormEnd,
  siteFields,
} from "./site-fields.js";

const HELPER_HINT =
  "When the site asks for a browser, the helper that you set up under Bot-check helper opens its page. The address of that page can have the words of a search in it, and never a cookie, a password or a key.";

// A site that a definition describes, with the fields that it asks for.
export function DefinitionSiteForm({
  form: known,
  site,
  newer,
  pending,
  serverError,
  onSubmit,
  onCancel,
  onReopen,
}: Readonly<{
  form: SiteFormFields;
  // The site that is being changed, or nothing for a new one.
  site: IndexerSite | undefined;
  // The fields are the ones of the newer definition of the site.
  newer: boolean;
  pending: boolean;
  serverError: unknown;
  onSubmit: (input: IndexerSiteInput) => void;
  onCancel: () => void;
  // Loads the fields of the definition of now.
  onReopen: () => void;
}>): ReactNode {
  const formId = useId();
  const form = useRef<HTMLFormElement>(null);
  const summaryRef = useRef<HTMLDivElement>(null);
  const saving = useSavingForm(pending);
  const confirmed = useRef(false);
  // The last one went out as a confirmed login, or is for a new picture.
  const wasConfirmed = useRef(false);
  const asksForPicture = useRef(false);
  const answer = useAnswer(serverError);
  const [errors, setErrors] = useState<DefinitionSiteErrors>({});
  const shown =
    answer.error instanceof ApiError
      ? { ...definitionSiteServerErrors(answer.error.fields), ...errors }
      : errors;
  // It stays while somebody types, until the form goes out again.
  const picture = pictureOf(serverError);
  const summary =
    picture === undefined ? describeSiteError(answer.error) : undefined;
  const { field, after } = siteFields(formId, shown);
  // An address that the operator chose is in no definition, and stays.
  const hasMoved = newer && site?.definition?.update?.state === "moved";
  const movedTo = hasMoved ? known.addresses[0] : undefined;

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
    const entered = new FormData(event.currentTarget);
    const isNew = asksForPicture.current;
    asksForPicture.current = false;
    const answered = entered.get(PICTURE_ANSWER);
    // Without the field, the browser could not show the picture.
    const read = isNew || answered === null ? undefined : picture;
    const text = typeof answered === "string" ? answered.trim() : "";
    // The wish to send a refused login again also holds for its picture.
    const confirms =
      confirmed.current ||
      (wasConfirmed.current && (isNew || picture !== undefined));
    confirmed.current = false;
    if (read !== undefined && text === "") {
      setErrors({ [PICTURE_ANSWER]: "Enter what the picture shows." });
      const field = event.currentTarget.elements.namedItem(PICTURE_ANSWER);
      if (field instanceof HTMLElement) {
        field.focus();
      }
      return;
    }
    const result = readDefinitionSiteInput(entered, known, site);
    if ("input" in result) {
      setErrors({});
      saving.hold();
      wasConfirmed.current = confirms;
      onSubmit({
        ...result.input,
        ...(confirms ? { confirm_login: true } : {}),
        ...(read === undefined
          ? {}
          : { picture: { ticket: read.ticket, answer: text } }),
      });
      return;
    }
    setErrors(result.errors);
    const first = [...event.currentTarget.elements].find(
      (element) =>
        element instanceof HTMLElement &&
        result.errors[element.getAttribute("name") ?? ""] !== undefined,
    );
    if (first instanceof HTMLElement) {
      first.focus();
    }
  }

  function showNewPicture(): void {
    asksForPicture.current = true;
    form.current?.requestSubmit();
  }

  return (
    <form
      ref={form}
      onSubmit={handleSubmit}
      onChange={() => {
        answer.forget();
        setErrors({});
      }}
      aria-label={
        site === undefined ? `Add ${known.name}` : `Change ${site.name}`
      }
      noValidate
      aria-busy={pending}
    >
      {summary === undefined ? null : (
        <div role="alert" tabIndex={-1} ref={summaryRef}>
          <p>{summary}</p>
          {answer.error instanceof ApiError &&
          answer.error.code === "indexer_definition_changed" ? (
            <button type="button" onClick={onReopen}>
              Open the form again
            </button>
          ) : null}
          {asksToConfirmLogin(answer.error) ? (
            <button
              type="button"
              disabled={pending}
              onClick={() => {
                confirmed.current = true;
                form.current?.requestSubmit();
              }}
            >
              Send this login again
            </button>
          ) : null}
          {wantsNewPicture(answer.error) ? (
            <button type="button" disabled={pending} onClick={showNewPicture}>
              Show a new picture
            </button>
          ) : null}
        </div>
      )}
      {picture === undefined ? null : (
        <PictureQuestion
          picture={picture}
          code={codeOfApp(known.settings)}
          error={errors[PICTURE_ANSWER]}
          onNewPicture={showNewPicture}
        />
      )}
      {site === undefined || movedTo === undefined ? null : (
        <p>
          The site was at {site.address} and is now at {movedTo}. Check that
          this is right. Then enter your login again: Bloom never sends the
          stored one to another address.
        </p>
      )}
      <AllowHost error={answer.error} form={form} />
      <FormFields locked={saving.isSaving}>
        <div>
          <label htmlFor={`${formId}-name`}>Name</label>
          <input
            {...field("name")}
            type="text"
            autoComplete="off"
            defaultValue={site?.name ?? known.name}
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
            list={`${formId}-addresses`}
            defaultValue={movedTo ?? site?.address ?? known.addresses[0]}
          />
          <datalist id={`${formId}-addresses`}>
            {known.addresses.map((address) => (
              <option key={address} value={address} />
            ))}
          </datalist>
          {after(
            "address",
            known.addresses.length > 1
              ? `The site is also at ${known.addresses.slice(1).join(", ")}.`
              : "Change it only when the site has moved.",
          )}
        </div>
        <SettingFields
          formId={formId}
          errors={shown}
          settings={known.settings}
          values={site?.definition?.settings ?? {}}
          stored={
            movedTo === undefined
              ? (site?.definition?.stored_settings ?? [])
              : []
          }
        />
        {known.takes_helper === true ? (
          <div className="checkbox-field">
            <label htmlFor={`${formId}-use_helper`}>
              <input
                {...field("use_helper")}
                type="checkbox"
                defaultChecked={site?.definition?.uses_helper === true}
              />{" "}
              Use the helper for bot checks
            </label>
            {after(
              "use_helper",
              known.may_need_helper === true
                ? `The list says that this site can have a bot check. ${HELPER_HINT}`
                : HELPER_HINT,
            )}
          </div>
        ) : null}
        <LimitFields formId={formId} errors={shown} site={site} />
      </FormFields>
      <SiteFormEnd saving={saving} pending={pending} onCancel={onCancel} />
    </form>
  );
}
