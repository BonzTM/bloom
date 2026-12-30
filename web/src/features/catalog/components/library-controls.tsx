import { useId, type ReactNode, type SyntheticEvent } from "react";
import {
  catalogOrderSchema,
  catalogSortSchema,
  type CatalogSort,
  type CatalogTypeSummary,
} from "../api/catalog-schemas.js";
import { typePlural } from "./catalog-format.js";
import {
  ALL_ITEMS,
  cleanName,
  MAX_NAME_SEARCH,
  naturalOrder,
  STALE_WINDOWS,
  type LibraryView,
  type StaleWindow,
} from "./library-view.js";

export const SORT_LABELS: Readonly<Record<CatalogSort, string>> = {
  name: "Name",
  date_added: "Date added",
  premiere_date: "Release date",
  plays: "Plays",
  watch_time: "Watch time",
  last_played: "Last played",
};

type LibraryControlsProps = Readonly<{
  view: LibraryView;
  types: readonly CatalogTypeSummary[];
  onChange: (change: Partial<LibraryView>) => void;
}>;

// What the browse list shows: a name search, the kind of item, whether to look
// at items that left the server, and the order.
export function LibraryControls({
  view,
  types,
  onChange,
}: LibraryControlsProps): ReactNode {
  const id = useId();
  return (
    <div className="library-controls">
      <NameSearch
        name={view.name}
        onSearch={(name) => {
          onChange({ name });
        }}
      />
      <div className="library-control">
        <label htmlFor={`${id}-type`}>Item type</label>
        <select
          id={`${id}-type`}
          value={view.type}
          onChange={(event) => {
            onChange({ type: event.target.value });
          }}
        >
          <option value="">Titles</option>
          {typeOptions(view.type, types).map((type) => (
            <option key={type} value={type}>
              {typePlural(type)}
            </option>
          ))}
          <option value={ALL_ITEMS}>Every item</option>
        </select>
      </div>
      <div className="library-control">
        <label htmlFor={`${id}-removed`}>Availability</label>
        <select
          id={`${id}-removed`}
          value={view.removed ? "removed" : ""}
          onChange={(event) => {
            onChange({ removed: event.target.value === "removed" });
          }}
        >
          <option value="">On the server</option>
          <option value="removed">Removed</option>
        </select>
      </div>
      <SortControls view={view} onChange={onChange} />
    </div>
  );
}

// The types the catalog holds, plus one from the address that it no longer
// lists, so the select always shows what is applied.
function typeOptions(
  selected: string,
  types: readonly CatalogTypeSummary[],
): readonly string[] {
  const known = types.map((type) => type.item_type);
  return selected === "" || selected === ALL_ITEMS || known.includes(selected)
    ? known
    : [...known, selected];
}

function NameSearch({
  name,
  onSearch,
}: Readonly<{ name: string; onSearch: (name: string) => void }>): ReactNode {
  const id = useId();
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const value = new FormData(event.currentTarget).get("q");
    onSearch(cleanName(typeof value === "string" ? value : ""));
  }
  return (
    <form
      role="search"
      aria-label="Search this library"
      className="library-search"
      onSubmit={handleSubmit}
      noValidate
    >
      <div className="library-control">
        <label htmlFor={id}>Name</label>
        <input
          id={id}
          key={name}
          name="q"
          type="search"
          autoComplete="off"
          maxLength={MAX_NAME_SEARCH}
          defaultValue={name}
        />
      </div>
      <button type="submit">Search</button>
      {name === "" ? null : (
        <button
          type="button"
          onClick={() => {
            onSearch("");
          }}
        >
          Clear
        </button>
      )}
    </form>
  );
}

function SortControls({
  view,
  onChange,
}: Omit<LibraryControlsProps, "types">): ReactNode {
  const id = useId();
  return (
    <>
      <div className="library-control">
        <label htmlFor={`${id}-sort`}>Sort by</label>
        <select
          id={`${id}-sort`}
          value={view.sort}
          onChange={(event) => {
            const parsed = catalogSortSchema.safeParse(event.target.value);
            if (parsed.success) {
              onChange({
                sort: parsed.data,
                order: naturalOrder(parsed.data),
              });
            }
          }}
        >
          {catalogSortSchema.options.map((option) => (
            <option key={option} value={option}>
              {SORT_LABELS[option]}
            </option>
          ))}
        </select>
      </div>
      <div className="library-control">
        <label htmlFor={`${id}-order`}>Order</label>
        <select
          id={`${id}-order`}
          value={view.order}
          onChange={(event) => {
            const parsed = catalogOrderSchema.safeParse(event.target.value);
            if (parsed.success) {
              onChange({ order: parsed.data });
            }
          }}
        >
          <option value="desc">Descending</option>
          <option value="asc">Ascending</option>
        </select>
      </div>
    </>
  );
}

export function StaleWindowSelect({
  days,
  onChange,
}: Readonly<{
  days: StaleWindow;
  onChange: (days: StaleWindow) => void;
}>): ReactNode {
  const id = useId();
  return (
    <div className="filter">
      <label htmlFor={id}>No play for</label>
      <select
        id={id}
        value={String(days)}
        onChange={(event) => {
          const next = STALE_WINDOWS.find(
            (option) => String(option) === event.target.value,
          );
          if (next !== undefined) {
            onChange(next);
          }
        }}
      >
        {STALE_WINDOWS.map((option) => (
          <option key={option} value={option}>
            {String(option)} days
          </option>
        ))}
      </select>
    </div>
  );
}
