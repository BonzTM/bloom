import type { ReactNode } from "react";
import { NavIcon } from "../../../app/nav-icons.js";
import type { BrowseFilter } from "../api/browse-schemas.js";
import type { MediaKind } from "../api/requests-schemas.js";
import { useFilterName, useWatchProviders } from "../hooks/browse-queries.js";
import { useGenres } from "../hooks/requests-queries.js";
import { NETWORKS, STUDIOS } from "./brands.js";
import { languageName } from "./detail-format.js";

export type FilterChip = Readonly<{
  key: string;
  label: string;
  // The filter without what this chip stands for.
  without: BrowseFilter;
}>;

// Every filter in use as a chip that removes it, in the drawer's order.
export function BrowseChips({
  chips,
  onChange,
  onClear,
}: Readonly<{
  chips: readonly FilterChip[];
  onChange: (filter: BrowseFilter) => void;
  onClear: () => void;
}>): ReactNode {
  if (chips.length === 0) {
    return null;
  }
  return (
    <ul className="filter-chips" aria-label="Filters in use">
      {chips.map((chip) => (
        <li key={chip.key}>
          <button
            type="button"
            className="filter-chip"
            onClick={() => {
              onChange(chip.without);
            }}
          >
            <span className="visually-hidden">Remove filter: </span>
            {chip.label}
            <NavIcon name="close" />
          </button>
        </li>
      ))}
      <li>
        <button type="button" className="btn-ghost" onClick={onClear}>
          Clear all
        </button>
      </li>
    </ul>
  );
}

// The chips of a filter. A name still loading, or one TMDB no longer knows,
// falls back to what kind of filter it is.
export function useFilterChips(
  accountId: string,
  kind: MediaKind,
  filter: BrowseFilter,
): readonly FilterChip[] {
  const genres = useGenres(accountId, kind, filter.genres.length > 0);
  const services = useWatchProviders(
    accountId,
    kind,
    filter.region,
    filter.providers.length > 0,
  );
  const studio = useBrandName(accountId, "studios", filter.studio);
  const network = useBrandName(accountId, "networks", filter.network);
  const keyword = useFilterName(accountId, "keywords", filter.keyword);
  return [
    ...filter.genres.map((id) => ({
      key: `genre-${String(id)}`,
      label: genres.data?.find((genre) => genre.id === id)?.name ?? "Genre",
      without: { ...filter, genres: filter.genres.filter((g) => g !== id) },
    })),
    ...rangeChips(filter),
    ...filter.providers.map((id) => ({
      key: `provider-${String(id)}`,
      label:
        services.data?.items.find((service) => service.id === id)?.name ??
        "Streaming service",
      without: {
        ...filter,
        providers: filter.providers.filter((p) => p !== id),
      },
    })),
    ...chipWhen(filter.studio !== undefined, "studio", studio ?? "Studio", {
      ...filter,
      studio: undefined,
    }),
    ...chipWhen(filter.network !== undefined, "network", network ?? "Network", {
      ...filter,
      network: undefined,
    }),
    ...chipWhen(
      filter.keyword !== undefined,
      "keyword",
      keyword.data === undefined ? "Keyword" : `“${keyword.data.name}”`,
      { ...filter, keyword: undefined },
    ),
  ];
}

// The chips that need no name from the server.
export function rangeChips(filter: BrowseFilter): readonly FilterChip[] {
  const years = rangeLabel(filter.yearFrom, filter.yearTo, "", [
    "From ",
    "Until ",
  ]);
  const runtime = rangeLabel(filter.runtimeMin, filter.runtimeMax, " min", [
    "At least ",
    "At most ",
  ]);
  return [
    ...chipWhen(years !== "", "years", years, {
      ...filter,
      yearFrom: undefined,
      yearTo: undefined,
    }),
    ...chipWhen(
      filter.language !== undefined,
      "language",
      languageName(filter.language ?? ""),
      { ...filter, language: undefined },
    ),
    ...chipWhen(
      filter.rating !== undefined,
      "rating",
      `Rated ${String(filter.rating)}+`,
      { ...filter, rating: undefined },
    ),
    ...chipWhen(runtime !== "", "runtime", runtime, {
      ...filter,
      runtimeMin: undefined,
      runtimeMax: undefined,
    }),
  ];
}

function chipWhen(
  used: boolean,
  key: string,
  label: string,
  without: BrowseFilter,
): readonly FilterChip[] {
  return used ? [{ key, label, without }] : [];
}

function rangeLabel(
  low: number | undefined,
  high: number | undefined,
  unit: string,
  [from, until]: readonly [string, string],
): string {
  if (low !== undefined && high !== undefined) {
    return low === high
      ? `${String(low)}${unit}`
      : `${String(low)}–${String(high)}${unit}`;
  }
  if (low !== undefined) {
    return `${from}${String(low)}${unit}`;
  }
  return high === undefined ? "" : `${until}${String(high)}${unit}`;
}

// The offered brands are named at once; any other, such as a small studio
// linked from a title, is looked up.
export function useBrandName(
  accountId: string,
  list: "studios" | "networks",
  id: number | undefined,
): string | undefined {
  const brands = list === "studios" ? STUDIOS : NETWORKS;
  const known = brands.find((brand) => brand.id === id)?.name;
  const found = useFilterName(
    accountId,
    list,
    known === undefined ? id : undefined,
  );
  return known ?? found.data?.name;
}
