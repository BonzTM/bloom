import {
  useEffect,
  useEffectEvent,
  useId,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { useSearchParams } from "react-router-dom";
import { KEEP_PLACE } from "../app/keep-place.js";
import { AsyncStatus } from "../components/async-status.js";
import { MediaRow } from "../components/media-row.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import { searchQuerySchema } from "../features/requests/api/metadata-schemas.js";
import {
  searchKindSchema,
  type PersonMatch,
  type SearchKind,
} from "../features/requests/api/search-schemas.js";
import { LoadMore } from "../features/requests/components/load-more.js";
import { mergePages } from "../features/requests/components/merge-pages.js";
import { PersonCard } from "../features/requests/components/person-card.js";
import { describeSearchError } from "../features/requests/components/request-errors.js";
import { kindLabel } from "../features/requests/components/request-format.js";
import { TitleGrid } from "../features/requests/components/title-grid.js";
import { useSearchPages } from "../features/requests/hooks/search-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { useDebounced } from "../lib/react/use-debounced.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

const DEBOUNCE_MS = 300;

export default function SearchRoute(): ReactNode {
  usePageTitle(pageTitle("Search"));
  const session = useSession();
  const accountId = session.data?.account.id;
  // The route guard only renders this page for a signed-in account. Keying
  // the page on the account remounts it when the principal changes.
  if (accountId === undefined) {
    return null;
  }
  return <SearchPage key={accountId} accountId={accountId} />;
}

// Search results for the query in the address, which the top bar's search
// box sets. The form here refines the query and the kind.
function SearchPage({ accountId }: Readonly<{ accountId: string }>): ReactNode {
  const [params, setParams] = useSearchParams();
  const query = readQuery(params.get("q"));
  const kind = readKind(params.get("kind"));
  const results = useSearchPages(accountId, query, kind);
  const denial = accessDenial(results.error);
  useSessionRecheck(denial !== undefined, results.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  return (
    <>
      <h1>Search</h1>
      <p className="page-intro">
        Find a movie, series, or person on The Movie Database, then open a title
        to ask for it.
      </p>
      <SearchForm
        query={query}
        kind={kind}
        onSearch={(next, nextKind) => {
          if (next === query && nextKind === kind) {
            return;
          }
          setParams(
            nextKind === undefined ? { q: next } : { q: next, kind: nextKind },
            // Refining a search is one step back, not one per letter.
            { ...KEEP_PLACE, replace: query !== "" },
          );
        }}
      />
      <SearchResults query={query} results={results} />
    </>
  );
}

function readQuery(raw: string | null): string {
  const parsed = searchQuerySchema.safeParse(raw ?? "");
  return parsed.success ? parsed.data : "";
}

function readKind(raw: string | null): SearchKind | undefined {
  const parsed = searchKindSchema.safeParse(raw);
  return parsed.success ? parsed.data : undefined;
}

const KIND_LABELS: Readonly<Record<SearchKind, string>> = {
  movie: kindLabel("movie"),
  series: kindLabel("series"),
  person: "People",
};

type SearchFormProps = Readonly<{
  query: string;
  kind: SearchKind | undefined;
  onSearch: (query: string, kind: SearchKind | undefined) => void;
}>;

// The query lives in the URL, so a result page can be shared and the back
// button returns to it. Typing searches once it settles; the button and
// Enter search at once.
function SearchForm({ query, kind, onSearch }: SearchFormProps): ReactNode {
  const id = useId();
  const [text, setText] = useState(query);
  const [known, setKnown] = useState(query);
  // The top bar and the back button change the address from outside. What is
  // being typed here is only replaced when it says something else.
  if (known !== query) {
    setKnown(query);
    if (readQuery(text) !== query) {
      setText(query);
    }
  }
  const settled = readQuery(useDebounced(text, DEBOUNCE_MS));
  const searchSettled = useEffectEvent((next: string) => {
    if (next !== "" && next === readQuery(text)) {
      onSearch(next, kind);
    }
  });
  useEffect(() => {
    searchSettled(settled);
  }, [settled]);
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const next = readQuery(text);
    if (next !== "") {
      onSearch(next, kind);
    }
  }
  return (
    <form
      role="search"
      aria-label="Search titles"
      onSubmit={handleSubmit}
      noValidate
    >
      <div className="search-row">
        <label htmlFor={`${id}-q`}>Title or name</label>
        <input
          id={`${id}-q`}
          name="q"
          type="search"
          autoComplete="off"
          maxLength={200}
          value={text}
          onChange={(event) => {
            setText(event.currentTarget.value);
          }}
        />
        <label htmlFor={`${id}-kind`}>Kind</label>
        <select
          id={`${id}-kind`}
          name="kind"
          value={kind ?? ""}
          disabled={query === ""}
          onChange={(event) => {
            onSearch(query, readKind(event.currentTarget.value));
          }}
        >
          <option value="">Everything</option>
          {searchKindSchema.options.map((option) => (
            <option key={option} value={option}>
              {KIND_LABELS[option]}
            </option>
          ))}
        </select>
        <button type="submit" className="btn-primary">
          Search
        </button>
      </div>
    </form>
  );
}

function SearchResults({
  query,
  results,
}: Readonly<{
  query: string;
  results: ReturnType<typeof useSearchPages>;
}>): ReactNode {
  if (query === "") {
    return <p>Type a title or a name to search The Movie Database.</p>;
  }
  if (results.status === "pending") {
    return <AsyncStatus>Searching for {query}…</AsyncStatus>;
  }
  if (results.data === undefined) {
    return (
      <>
        <AsyncStatus kind="alert">
          {describeSearchError(results.error)}
        </AsyncStatus>
        <button
          type="button"
          onClick={() => {
            void results.refetch();
          }}
        >
          Retry
        </button>
      </>
    );
  }
  const titles = mergePages(results.data.pages);
  const people = mergePeople(results.data.pages);
  const count = titles.length + people.length;
  if (count === 0 && !results.hasNextPage) {
    return <p role="status">Nothing matches {query}.</p>;
  }
  return (
    <>
      <p role="status">{resultCount(count, results.hasNextPage, query)}</p>
      <PeopleFound people={people} alone={titles.length === 0} />
      {titles.length > 0 && people.length > 0 ? <h2>Titles</h2> : null}
      {titles.length === 0 ? null : (
        <TitleGrid label={`Results for ${query}`} titles={titles} />
      )}
      <LoadMore noun="results" query={results} />
    </>
  );
}

// Beside titles, people take one sideways row, so the titles stay in view.
function PeopleFound({
  people,
  alone,
}: Readonly<{ people: readonly PersonMatch[]; alone: boolean }>): ReactNode {
  if (people.length === 0) {
    return null;
  }
  const cards = people.map((person) => (
    <li key={person.id}>
      <PersonCard person={person} />
    </li>
  ));
  if (!alone) {
    return <MediaRow title="People">{cards}</MediaRow>;
  }
  return (
    <ul className="people-grid" aria-label="People">
      {cards}
    </ul>
  );
}

function resultCount(count: number, more: boolean, query: string): string {
  const noun = count === 1 ? "result" : "results";
  return more
    ? `Showing the first ${String(count)} ${noun} for ${query}.`
    : `${String(count)} ${noun} for ${query}.`;
}

// Every person of the loaded pages, each once.
function mergePeople(
  pages: readonly Readonly<{ people: readonly PersonMatch[] }>[],
): readonly PersonMatch[] {
  const people = new Map<number, PersonMatch>();
  for (const person of pages.flatMap((page) => page.people)) {
    people.set(person.id, people.get(person.id) ?? person);
  }
  return [...people.values()];
}
