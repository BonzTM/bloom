import { useId, useState, type ReactNode } from "react";
import type { LibraryAccess, LibraryChoice } from "../api/people-schemas.js";

type LibraryPickerProps = Readonly<{
  libraries: readonly LibraryChoice[];
  initial: LibraryAccess;
}>;

// Every library, or a chosen few. The answer is read from the form with
// readLibraryAccess, so the picker fits any uncontrolled form.
export function LibraryPicker({
  libraries,
  initial,
}: LibraryPickerProps): ReactNode {
  const id = useId();
  const [all, setAll] = useState(initial.all);
  return (
    <fieldset className="field">
      <legend>Libraries</legend>
      <label className="choice">
        <input
          type="radio"
          name="library_scope"
          value="all"
          checked={all}
          onChange={() => {
            setAll(true);
          }}
        />
        All libraries, including new ones
      </label>
      <label className="choice">
        <input
          type="radio"
          name="library_scope"
          value="chosen"
          checked={!all}
          aria-controls={`${id}-chosen`}
          onChange={() => {
            setAll(false);
          }}
        />
        Only these libraries
      </label>
      <div id={`${id}-chosen`} className="library-choices" hidden={all}>
        {libraries.length === 0 ? (
          <p className="field-hint">This server has no libraries.</p>
        ) : (
          libraries.map((library) => (
            <label key={library.id} className="choice">
              <input
                type="checkbox"
                name="library_ids"
                value={library.id}
                defaultChecked={
                  initial.all || initial.library_ids.includes(library.id)
                }
              />
              {library.name}
            </label>
          ))
        )}
      </div>
    </fieldset>
  );
}

export function readLibraryAccess(data: FormData): LibraryAccess {
  if (data.get("library_scope") !== "chosen") {
    return { all: true, library_ids: [] };
  }
  return {
    all: false,
    library_ids: data
      .getAll("library_ids")
      .filter((id): id is string => typeof id === "string"),
  };
}
