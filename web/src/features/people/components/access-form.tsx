import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { ActionFailed } from "../../requests/components/list-states.js";
import type {
  LibraryAccess,
  LibraryChoice,
  Person,
  PersonChange,
} from "../api/people-schemas.js";
import { LibraryPicker, readLibraryAccess } from "./library-picker.js";
import { focusInvalidLimit, LimitsFields } from "./limits-fields.js";
import { changedLimits, readLimits, type LimitErrors } from "./limits-input.js";

type AccessFormProps = Readonly<{
  person: Person;
  libraries: readonly LibraryChoice[];
  pending: boolean;
  saved: boolean;
  failure: string | undefined;
  onSubmit: (change: PersonChange, onSaved: () => void) => void;
}>;

// Library access and limits, saved together as one policy change. Edits are
// measured against what the form showed when it opened or last saved. Someone
// else's change that arrives meanwhile is not on screen, so comparing with it
// would send the old values back and undo it.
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
  const [unchanged, setUnchanged] = useState(false);
  const [shown, setShown] = useState(person);
  const blocked = person.blocked_library_ids ?? [];

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const result = readLimits(data, shown);
    if (result.errors !== undefined) {
      setErrors(result.errors);
      focusInvalidLimit(event.currentTarget, result.errors);
      return;
    }
    setErrors({});
    // Only what was changed is sent, so a value the media server holds and
    // Bloom would refuse never blocks an unrelated change.
    const change: PersonChange = changedLimits(result.limits, shown);
    if (blocked.length === 0) {
      const access = readLibraryAccess(data);
      if (!sameAccess(access, shown.library_access, libraries)) {
        change.library_access = access;
      }
    }
    const nothing = Object.keys(change).length === 0;
    setUnchanged(nothing);
    if (!nothing) {
      onSubmit(change, () => {
        setShown((before) => ({
          ...before,
          ...result.limits,
          library_access: change.library_access ?? before.library_access,
        }));
      });
    }
  }

  return (
    <form
      onSubmit={handleSubmit}
      aria-label={`What ${person.name} can use`}
      noValidate
      aria-busy={pending}
    >
      <ActionFailed summary={failure} />
      {blocked.length > 0 ? (
        <BlockedLibraries
          name={person.name}
          blocked={blocked}
          libraries={libraries}
        />
      ) : (
        <LibraryPicker libraries={libraries} initial={shown.library_access} />
      )}
      <LimitsFields formId={formId} initial={shown} errors={errors} />
      <div className="form-actions">
        <button type="submit" className="btn-primary" disabled={pending}>
          {pending ? "Saving…" : "Save access"}
        </button>
      </div>
      <p role="status">
        {unchanged ? "Nothing was changed." : saved ? "Access saved." : ""}
      </p>
    </form>
  );
}

// Compares what the form can show: a library the server no longer lists is
// not a choice the person at the form made.
function sameAccess(
  next: LibraryAccess,
  current: LibraryAccess,
  libraries: readonly LibraryChoice[],
): boolean {
  if (next.all || current.all) {
    return next.all === current.all;
  }
  return libraries.every(
    ({ id }) =>
      next.library_ids.includes(id) === current.library_ids.includes(id),
  );
}

type BlockedLibrariesProps = Readonly<{
  name: string;
  blocked: readonly string[];
  libraries: readonly LibraryChoice[];
}>;

// The media server lets nobody change this list through its API, and ignores
// the allowed libraries while it exists, so offering a choice would mislead.
function BlockedLibraries({
  name,
  blocked,
  libraries,
}: BlockedLibrariesProps): ReactNode {
  const names = blocked.map(
    (id) =>
      libraries.find((library) => library.id === id)?.name ??
      "a removed library",
  );
  return (
    <p>
      {name} sees every library except {names.join(", ")}. An older version of
      the media server stored this block list, and it cannot be changed from
      Bloom. To choose libraries for {name}, create a new user for them.
    </p>
  );
}
