import {
  useId,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { useNavigate } from "react-router-dom";
import { NavIcon } from "../../../app/nav-icons.js";
import { useDebounced } from "../../../lib/react/use-debounced.js";
import { useSession } from "../../auth/hooks/auth-queries.js";
import { personPath } from "../api/person-schemas.js";
import type { MetadataDiscoverTitle } from "../api/metadata-schemas.js";
import type { MetadataSearchResponse } from "../api/search-schemas.js";
import { useSearchSuggestions } from "../hooks/search-queries.js";
import { personDetail } from "./person-card.js";
import { Poster } from "./poster.js";
import { ProfilePhoto } from "./profile-photo.js";
import { kindLabel, titleWithYear } from "./request-format.js";
import { markLabel, titleMark } from "./title-card.js";
import { titlePath } from "./title-grid.js";

const DEBOUNCE_MS = 250;
const MIN_LETTERS = 2;
const MAX_TITLES = 6;
const MAX_PEOPLE = 3;

type Suggestion = Readonly<{
  key: string;
  to: string;
  name: string;
  detail: string;
  art: ReactNode;
}>;

// One search box for the whole app. It suggests titles and people while the
// person types and, on Enter, lands on the search page, which owns the full
// results. It follows the ARIA combobox pattern with a list popup: the focus
// stays in the box, the arrow keys move through the list, Enter opens the
// marked entry, and Escape closes the list.
export function GlobalSearch(): ReactNode {
  const navigate = useNavigate();
  const id = useId();
  const accountId = useSession().data?.account.id ?? "";
  const [text, setText] = useState("");
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const typed = text.trim();
  const query = useDebounced(typed, DEBOUNCE_MS);
  const wanted = open && typed.length >= MIN_LETTERS;
  const matches = useSearchSuggestions(
    accountId,
    wanted && query.length >= MIN_LETTERS ? query : "",
  );
  const suggestions = wanted ? suggest(matches.data, typed) : [];
  const shown = suggestions.length > 0;
  const current = active < suggestions.length ? active : -1;

  function leaveFor(to: string): void {
    setOpen(false);
    setActive(-1);
    void navigate(to);
  }
  function choose(suggestion: Suggestion, index: number): void {
    // The last entry searches for the text, so the text stays.
    if (index < suggestions.length - 1) {
      setText("");
    }
    leaveFor(suggestion.to);
  }
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const suggestion = suggestions[current];
    if (suggestion !== undefined) {
      choose(suggestion, current);
    } else if (typed !== "") {
      leaveFor(searchPath(typed));
    }
  }
  function handleKey(event: KeyboardEvent<HTMLInputElement>): void {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      setOpen(true);
      setActive(
        nextIndex(
          shown ? current : -1,
          suggestions.length,
          event.key === "ArrowDown" ? 1 : -1,
        ),
      );
    } else if (event.key === "Escape" && shown) {
      // A search box empties itself on Escape; the first press only closes.
      event.preventDefault();
      setOpen(false);
      setActive(-1);
    }
  }
  return (
    <form role="search" className="global-search" onSubmit={handleSubmit}>
      <label htmlFor={id} className="visually-hidden">
        Search movies and series
      </label>
      <NavIcon name="search" />
      <input
        id={id}
        name="q"
        type="search"
        role="combobox"
        aria-autocomplete="list"
        aria-expanded={shown}
        aria-controls={`${id}-list`}
        aria-activedescendant={
          current === -1 ? undefined : `${id}-option-${String(current)}`
        }
        placeholder="Search movies, series, people"
        autoComplete="off"
        maxLength={200}
        value={text}
        onChange={(event) => {
          setText(event.currentTarget.value);
          setOpen(true);
          setActive(-1);
        }}
        onKeyDown={handleKey}
        onBlur={() => {
          setOpen(false);
          setActive(-1);
        }}
      />
      <ul
        id={`${id}-list`}
        role="listbox"
        aria-label="Suggestions"
        className="search-suggestions"
        hidden={!shown}
      >
        {suggestions.map((suggestion, index) => (
          <SuggestionOption
            key={suggestion.key}
            id={`${id}-option-${String(index)}`}
            suggestion={suggestion}
            active={index === current}
            onChoose={() => {
              choose(suggestion, index);
            }}
          />
        ))}
      </ul>
      <span role="status" className="visually-hidden">
        {shown ? announcement(suggestions.length - 1) : ""}
      </span>
    </form>
  );
}

function SuggestionOption({
  id,
  suggestion,
  active,
  onChoose,
}: Readonly<{
  id: string;
  suggestion: Suggestion;
  active: boolean;
  onChoose: () => void;
}>): ReactNode {
  return (
    // The box handles the keyboard for every option, as the pattern asks.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events
    <li
      id={id}
      role="option"
      aria-selected={active}
      tabIndex={-1}
      ref={(element) => {
        if (active && typeof element?.scrollIntoView === "function") {
          element.scrollIntoView({ block: "nearest" });
        }
      }}
      onMouseDown={(event) => {
        // Keep the focus in the box, or its blur would close the list first.
        event.preventDefault();
      }}
      onClick={onChoose}
    >
      {suggestion.art}
      <span className="search-suggestion-text">
        <span>{suggestion.name}</span>{" "}
        <span className="search-suggestion-detail">{suggestion.detail}</span>
      </span>
    </li>
  );
}

// "Movie", or "Movie · Available" when Bloom knows more about it.
function titleDetail(title: MetadataDiscoverTitle): string {
  const mark = titleMark(title.availability);
  const kind = kindLabel(title.kind);
  return mark === undefined ? kind : `${kind} · ${markLabel(mark)}`;
}

function searchPath(query: string): string {
  return `/search?q=${encodeURIComponent(query)}`;
}

// The best titles, then the best people, then the way to everything.
function suggest(
  matches: MetadataSearchResponse | undefined,
  typed: string,
): readonly Suggestion[] {
  if (matches === undefined) {
    return [];
  }
  const titles = matches.items.slice(0, MAX_TITLES).map((title) => ({
    key: `${title.kind}-${title.provider_id}`,
    to: titlePath(title),
    name: titleWithYear(title),
    detail: titleDetail(title),
    art: (
      <Poster posterPath={title.poster_path} title={title.title} size="w342" />
    ),
  }));
  const people = matches.people.slice(0, MAX_PEOPLE).map((person) => ({
    key: `person-${String(person.id)}`,
    to: personPath(person.id),
    name: person.name,
    detail: personDetail(person),
    art: <ProfilePhoto path={person.profile_path} />,
  }));
  if (titles.length + people.length === 0) {
    return [];
  }
  return [
    ...titles,
    ...people,
    {
      key: "all",
      to: searchPath(typed),
      name: `See all results for “${typed}”`,
      detail: "",
      art: <NavIcon name="search" />,
    },
  ];
}

// Moves through the list and through "nothing marked" at either end, so the
// arrows also lead back to the typed text.
export function nextIndex(
  current: number,
  count: number,
  step: 1 | -1,
): number {
  const next = current + step;
  if (count === 0 || next === count) {
    return -1;
  }
  return next < -1 ? count - 1 : next;
}

function announcement(count: number): string {
  return count === 1
    ? "1 suggestion. Use the arrow keys to choose."
    : `${String(count)} suggestions. Use the arrow keys to choose.`;
}
