import { useId, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { KEEP_PLACE } from "../app/keep-place.js";
import { NavIcon } from "../app/nav-icons.js";
import { AsyncStatus } from "../components/async-status.js";
import {
  useSession,
  useSessionRecheck,
} from "../features/auth/hooks/auth-queries.js";
import {
  browseParams,
  browseSortSchema,
  EMPTY_FILTER,
  readBrowseFilter,
  type BrowseFilter,
  type BrowseSort,
} from "../features/requests/api/browse-schemas.js";
import type { MediaKind } from "../features/requests/api/requests-schemas.js";
import {
  BrowseChips,
  useFilterChips,
} from "../features/requests/components/browse-chips.js";
import { BrowseFilters } from "../features/requests/components/browse-filters.js";
import { InfiniteTitles } from "../features/requests/components/infinite-titles.js";
import { describeSearchError } from "../features/requests/components/request-errors.js";
import { SideDrawer } from "../features/requests/components/side-drawer.js";
import { useBrowseTitles } from "../features/requests/hooks/browse-queries.js";
import { accessDenial } from "../lib/api/errors.js";
import { AccessDeniedRoute } from "./access-denied-route.js";
import { pageTitle, usePageTitle } from "./use-page-title.js";

const HEADINGS: Readonly<Record<MediaKind, string>> = {
  movie: "Movies",
  series: "Series",
};

const SORT_LABELS: Readonly<Record<BrowseSort, string>> = {
  popularity: "Most popular",
  rating: "Highest rated",
  release_date: "Newest",
  title: "Title",
};

// Every movie or series on TMDB, narrowed by the filters in the address, so
// a narrowed list can be shared, bookmarked, and returned to.
export default function BrowseTitlesRoute({
  kind,
}: Readonly<{ kind: MediaKind }>): ReactNode {
  const accountId = useSession().data?.account.id;
  usePageTitle(pageTitle(HEADINGS[kind]));
  if (accountId === undefined) {
    return null;
  }
  return (
    <BrowseTitles
      key={`${accountId}-${kind}`}
      accountId={accountId}
      kind={kind}
    />
  );
}

function BrowseTitles({
  accountId,
  kind,
}: Readonly<{ accountId: string; kind: MediaKind }>): ReactNode {
  const [params, setParams] = useSearchParams();
  const [open, setOpen] = useState(false);
  const filter = readBrowseFilter(kind, params);
  const query = useBrowseTitles(accountId, kind, filter);
  const chips = useFilterChips(accountId, kind, filter);
  const denial = accessDenial(query.error);
  useSessionRecheck(denial !== undefined, query.errorUpdatedAt);
  if (denial === "forbidden") {
    return <AccessDeniedRoute />;
  }
  const change = (next: BrowseFilter): void => {
    setParams(browseParams(next), KEEP_PLACE);
  };
  const clear = (): void => {
    change({ ...EMPTY_FILTER, sort: filter.sort });
  };
  return (
    <>
      <div className="browse-head">
        <h1>{HEADINGS[kind]}</h1>
        <SortField
          sort={filter.sort}
          onChange={(sort) => {
            change({ ...filter, sort });
          }}
        />
        <button
          type="button"
          aria-haspopup="dialog"
          onClick={() => {
            setOpen(true);
          }}
        >
          <NavIcon name="filter" />
          Filters{chips.length === 0 ? "" : ` (${String(chips.length)})`}
        </button>
      </div>
      <BrowseChips chips={chips} onChange={change} onClear={clear} />
      <Results
        kind={kind}
        query={query}
        filtered={chips.length > 0}
        onClear={clear}
      />
      {open ? (
        <SideDrawer
          title="Filters"
          onClose={() => {
            setOpen(false);
          }}
        >
          <BrowseFilters
            accountId={accountId}
            kind={kind}
            filter={filter}
            onApply={(next) => {
              setOpen(false);
              change(next);
            }}
          />
        </SideDrawer>
      ) : null}
    </>
  );
}

function SortField({
  sort,
  onChange,
}: Readonly<{
  sort: BrowseSort;
  onChange: (sort: BrowseSort) => void;
}>): ReactNode {
  const id = useId();
  return (
    <div className="browse-sort">
      <label htmlFor={id}>Sort by</label>
      <select
        id={id}
        value={sort}
        onChange={(event) => {
          onChange(browseSortSchema.parse(event.currentTarget.value));
        }}
      >
        {browseSortSchema.options.map((option) => (
          <option key={option} value={option}>
            {SORT_LABELS[option]}
          </option>
        ))}
      </select>
    </div>
  );
}

function Results({
  kind,
  query,
  filtered,
  onClear,
}: Readonly<{
  kind: MediaKind;
  query: ReturnType<typeof useBrowseTitles>;
  filtered: boolean;
  onClear: () => void;
}>): ReactNode {
  const heading = HEADINGS[kind];
  if (query.status === "pending") {
    return <AsyncStatus>Loading {heading.toLowerCase()}…</AsyncStatus>;
  }
  if (query.data === undefined) {
    return (
      <>
        <AsyncStatus kind="alert">
          {describeSearchError(query.error)}
        </AsyncStatus>
        <button
          type="button"
          onClick={() => {
            void query.refetch();
          }}
        >
          Retry
        </button>
      </>
    );
  }
  // A page can hold nothing Bloom can show while a later one does.
  const empty = query.data.pages.every((page) => page.items.length === 0);
  if (empty && !query.hasNextPage) {
    return (
      <div className="browse-empty">
        <p role="status">
          No {heading.toLowerCase()} match{filtered ? " these filters" : ""}.
        </p>
        {filtered ? (
          <button type="button" onClick={onClear}>
            Clear filters
          </button>
        ) : null}
      </div>
    );
  }
  return <InfiniteTitles label={heading} query={query} />;
}
