import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { ActionFailed } from "../../requests/components/list-states.js";
import type {
  LibraryChoice,
  Person,
  PersonChange,
} from "../api/people-schemas.js";
import { LibraryPicker, readLibraryAccess } from "./library-picker.js";
import { focusInvalidLimit, LimitsFields } from "./limits-fields.js";
import { readLimits, type LimitErrors } from "./limits-input.js";

type AccessFormProps = Readonly<{
  person: Person;
  libraries: readonly LibraryChoice[];
  pending: boolean;
  saved: boolean;
  failure: string | undefined;
  onSubmit: (change: PersonChange) => void;
}>;

// Library access and limits, saved together as one policy change.
export function AccessForm({
  person,
  libraries,
  pending,
  saved,
  failure,
  onSubmit,
}: AccessFormProps): ReactNode {
  const formId = useId();
  const [errors, setErrors] = useState<LimitErrors>({});

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const result = readLimits(data);
    if (result.errors !== undefined) {
      setErrors(result.errors);
      focusInvalidLimit(event.currentTarget, result.errors);
      return;
    }
    setErrors({});
    onSubmit({ library_access: readLibraryAccess(data), ...result.limits });
  }

  return (
    <form
      onSubmit={handleSubmit}
      aria-label={`What ${person.name} can use`}
      noValidate
      aria-busy={pending}
    >
      <ActionFailed summary={failure} />
      <LibraryPicker libraries={libraries} initial={person.library_access} />
      <LimitsFields formId={formId} initial={person} errors={errors} />
      <div className="form-actions">
        <button type="submit" className="btn-primary" disabled={pending}>
          {pending ? "Saving…" : "Save access"}
        </button>
      </div>
      <p role="status">{saved ? "Access saved." : ""}</p>
    </form>
  );
}
