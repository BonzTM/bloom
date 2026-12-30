import {
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { endOfLocalDay, localDay } from "../../../lib/day.js";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import { ActionFailed } from "../../requests/components/list-states.js";
import {
  expiryActionSchema,
  MAX_ACCESS_DAYS,
  type Person,
  type PersonExpiryRequest,
} from "../api/people-schemas.js";

type ExpiryFormProps = Readonly<{
  person: Person;
  pending: boolean;
  failure: string | undefined;
  onSet: (request: PersonExpiryRequest) => void;
  onClear: () => void;
}>;

// The day a person's access ends, and what happens then.
export function ExpiryForm({
  person,
  pending,
  failure,
  onSet,
  onClear,
}: ExpiryFormProps): ReactNode {
  const formId = useId();
  const dayRef = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string>();
  const { expiry } = person;

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const day = data.get("day");
    const end = endOfLocalDay(typeof day === "string" ? day : "");
    const problem = dayProblem(end, new Date());
    setError(problem);
    if (end === undefined || problem !== undefined) {
      dayRef.current?.focus();
      return;
    }
    onSet({
      expires_at: end.toISOString(),
      action: expiryActionSchema.parse(data.get("action")),
    });
  }

  return (
    <form
      onSubmit={handleSubmit}
      aria-label={`When ${person.name}'s access ends`}
      noValidate
      aria-busy={pending}
    >
      <ActionFailed summary={failure} />
      <div>
        <label htmlFor={`${formId}-day`}>Last day of access</label>
        <input
          ref={dayRef}
          id={`${formId}-day`}
          name="day"
          type="date"
          min={localDay(new Date())}
          defaultValue={
            expiry === undefined ? "" : localDay(new Date(expiry.expires_at))
          }
          aria-invalid={error !== undefined}
          aria-describedby={fieldErrorId(formId, "day")}
        />
        <FieldError formId={formId} field="day" message={error} />
      </div>
      <div>
        <label htmlFor={`${formId}-action`}>After that</label>
        <select
          id={`${formId}-action`}
          name="action"
          defaultValue={expiry?.action ?? "disable"}
        >
          <option value="disable">Disable, keeping their user</option>
          <option value="delete">Delete from the server</option>
        </select>
      </div>
      <div className="form-actions">
        <button type="submit" className="btn-primary" disabled={pending}>
          {pending ? "Saving…" : "Save end date"}
        </button>
        {expiry === undefined ? null : (
          <button
            type="button"
            className="btn-ghost"
            disabled={pending}
            onClick={onClear}
          >
            Remove end date
          </button>
        )}
      </div>
    </form>
  );
}

const DAY_MS = 24 * 60 * 60 * 1000;

function dayProblem(end: Date | undefined, now: Date): string | undefined {
  if (end === undefined) {
    return "Choose a day.";
  }
  if (end <= now) {
    return "Choose today or a later day.";
  }
  return end.getTime() - now.getTime() > MAX_ACCESS_DAYS * DAY_MS
    ? "Choose a day within the next ten years."
    : undefined;
}
