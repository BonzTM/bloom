import type { ReactNode } from "react";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import type { Limits } from "../api/people-schemas.js";
import { megabits, type LimitErrors } from "./limits-input.js";

type LimitsFieldsProps = Readonly<{
  formId: string;
  initial: Limits;
  errors: LimitErrors;
}>;

// What a person may do beside watching. Read with readLimits.
export function LimitsFields({
  formId,
  initial,
  errors,
}: LimitsFieldsProps): ReactNode {
  return (
    <fieldset className="field">
      <legend>Limits</legend>
      <label className="choice">
        <input
          type="checkbox"
          name="allow_downloads"
          defaultChecked={initial.allow_downloads}
        />
        Allow downloads
      </label>
      <label className="choice">
        <input
          type="checkbox"
          name="allow_live_tv"
          defaultChecked={initial.allow_live_tv}
        />
        Allow Live TV
      </label>
      <div className="stack-tight">
        <label htmlFor={`${formId}-max_active_sessions`}>
          Devices signed in at once
        </label>
        <input
          id={`${formId}-max_active_sessions`}
          name="max_active_sessions"
          type="text"
          inputMode="numeric"
          autoComplete="off"
          placeholder="No limit"
          defaultValue={
            initial.max_active_sessions === 0
              ? ""
              : String(initial.max_active_sessions)
          }
          aria-invalid={errors.max_active_sessions !== undefined}
          aria-describedby={fieldErrorId(formId, "max_active_sessions")}
        />
        <FieldError
          formId={formId}
          field="max_active_sessions"
          message={errors.max_active_sessions}
        />
      </div>
      <div className="stack-tight">
        <label htmlFor={`${formId}-remote_bitrate`}>
          Bitrate away from home, in Mbps
        </label>
        <input
          id={`${formId}-remote_bitrate`}
          name="remote_bitrate"
          type="text"
          inputMode="decimal"
          autoComplete="off"
          placeholder="No limit"
          defaultValue={megabits(initial.remote_bitrate_limit)}
          aria-invalid={errors.remote_bitrate !== undefined}
          aria-describedby={fieldErrorId(formId, "remote_bitrate")}
        />
        <FieldError
          formId={formId}
          field="remote_bitrate"
          message={errors.remote_bitrate}
        />
      </div>
    </fieldset>
  );
}

// Moves focus to the first limit that needs attention.
export function focusInvalidLimit(
  form: HTMLFormElement,
  errors: LimitErrors,
): void {
  const name =
    errors.max_active_sessions !== undefined
      ? "max_active_sessions"
      : "remote_bitrate";
  const input = form.elements.namedItem(name);
  if (input instanceof HTMLInputElement) {
    input.focus();
  }
}
