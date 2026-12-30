import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { AsyncStatus } from "../../../components/async-status.js";
import {
  EMPTY_FILTER,
  MAX_FILTER_GENRES,
  MAX_FILTER_PROVIDERS,
  MAX_FILTER_RUNTIME,
  MAX_FILTER_YEAR,
  MIN_FILTER_YEAR,
  readBrowseFilter,
  type BrowseFilter,
} from "../api/browse-schemas.js";
import type { MediaKind } from "../api/requests-schemas.js";
import { useWatchProviders, useWatchRegions } from "../hooks/browse-queries.js";
import { useGenres } from "../hooks/requests-queries.js";
import { NETWORKS, STUDIOS } from "./brands.js";
import { useBrandName } from "./browse-chips.js";
import { languageName, tmdbImageUrl } from "./detail-format.js";

type BrowseFiltersProps = Readonly<{
  accountId: string;
  kind: MediaKind;
  filter: BrowseFilter;
  onApply: (filter: BrowseFilter) => void;
}>;

// The languages most titles on TMDB are made in.
const LANGUAGES = [
  ..."ar bn cs da de el en es fa fi fr he hi hu id it ja ko".split(" "),
  ..."ml ms nl no pl pt ro ru sv ta te th tr uk vi zh".split(" "),
];

const RATINGS = [9, 8, 7, 6, 5];

// The form inside the filter drawer. The fields are uncontrolled and applied
// together, so choosing several filters asks TMDB once and makes one entry
// in the browser's history.
export function BrowseFilters({
  accountId,
  kind,
  filter,
  onApply,
}: BrowseFiltersProps): ReactNode {
  const id = useId();
  const [error, setError] = useState("");
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const params = formParams(new FormData(event.currentTarget));
    const problem = filterProblem(params);
    setError(problem);
    if (problem === "") {
      onApply({
        ...readBrowseFilter(kind, params),
        keyword: filter.keyword,
        sort: filter.sort,
      });
    }
  }
  return (
    <form
      className="filter-form"
      aria-label="Filters"
      onSubmit={handleSubmit}
      noValidate
    >
      <div className="filter-form-fields">
        <GenreChoices
          accountId={accountId}
          kind={kind}
          chosen={filter.genres}
        />
        <RangeField
          legend={kind === "movie" ? "Release year" : "First aired"}
          names={["year_from", "year_to"]}
          values={[filter.yearFrom, filter.yearTo]}
          bounds={[MIN_FILTER_YEAR, MAX_FILTER_YEAR]}
        />
        <div className="filter-pair">
          <div>
            <label htmlFor={`${id}-language`}>Original language</label>
            <select
              id={`${id}-language`}
              name="language"
              defaultValue={filter.language ?? ""}
            >
              <option value="">Any</option>
              {languageOptions(filter.language).map(([code, name]) => (
                <option key={code} value={code}>
                  {name}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label htmlFor={`${id}-rating`}>Minimum rating</label>
            <select
              id={`${id}-rating`}
              name="rating"
              defaultValue={String(filter.rating ?? "")}
            >
              <option value="">Any</option>
              {withOption(RATINGS, filter.rating).map((rating) => (
                <option key={rating} value={rating}>
                  {rating}+
                </option>
              ))}
            </select>
          </div>
        </div>
        <RangeField
          legend="Runtime in minutes"
          names={["runtime_min", "runtime_max"]}
          values={[filter.runtimeMin, filter.runtimeMax]}
          bounds={[1, MAX_FILTER_RUNTIME]}
        />
        <BrandField accountId={accountId} kind={kind} filter={filter} />
        <StreamingField accountId={accountId} kind={kind} filter={filter} />
      </div>
      <footer className="filter-form-foot">
        <p role="alert" className="field-error">
          {error}
        </p>
        <button
          type="button"
          onClick={() => {
            onApply({ ...EMPTY_FILTER, sort: filter.sort });
          }}
        >
          Clear all
        </button>
        <button type="submit" className="btn-primary">
          Show results
        </button>
      </footer>
    </form>
  );
}

function formParams(data: FormData): URLSearchParams {
  const params = new URLSearchParams();
  for (const [name, value] of data) {
    if (typeof value === "string" && value.trim() !== "") {
      params.append(name, value.trim());
    }
  }
  return params;
}

// What is wrong with the form in words, or nothing. A value the address
// codec would quietly drop is named here instead.
export function filterProblem(params: URLSearchParams): string {
  return (
    rangeProblem(params, "year_from", "year_to", "year", [
      MIN_FILTER_YEAR,
      MAX_FILTER_YEAR,
    ]) ||
    rangeProblem(params, "runtime_min", "runtime_max", "runtime", [
      1,
      MAX_FILTER_RUNTIME,
    ]) ||
    countProblem(params, "genres", MAX_FILTER_GENRES) ||
    countProblem(params, "providers", MAX_FILTER_PROVIDERS)
  );
}

function rangeProblem(
  params: URLSearchParams,
  lowName: string,
  highName: string,
  noun: string,
  [min, max]: readonly [number, number],
): string {
  const values = [params.get(lowName), params.get(highName)];
  const outside = values.some(
    (value) =>
      value !== null &&
      (!/^\d+$/.test(value) || Number(value) < min || Number(value) > max),
  );
  if (outside) {
    return `Enter a ${noun} from ${String(min)} to ${String(max)}.`;
  }
  const [low, high] = values;
  return low != null && high != null && Number(low) > Number(high)
    ? `The first ${noun} must not be greater than the last.`
    : "";
}

function countProblem(
  params: URLSearchParams,
  name: "genres" | "providers",
  max: number,
): string {
  const noun = name === "genres" ? "genres" : "streaming services";
  return params.getAll(name).length > max
    ? `Choose at most ${String(max)} ${noun}.`
    : "";
}

function withOption<T>(options: readonly T[], used: T | undefined): T[] {
  return used === undefined || options.includes(used)
    ? [...options]
    : [used, ...options];
}

function languageOptions(
  used: string | undefined,
): readonly (readonly [string, string])[] {
  return withOption(LANGUAGES, used)
    .map((code) => [code, languageName(code)] as const)
    .sort((a, b) => a[1].localeCompare(b[1], "en"));
}

function RangeField({
  legend,
  names,
  values,
  bounds,
}: Readonly<{
  legend: string;
  names: readonly [string, string];
  values: readonly [number | undefined, number | undefined];
  bounds: readonly [number, number];
}>): ReactNode {
  const id = useId();
  return (
    <fieldset className="filter-field">
      <legend>{legend}</legend>
      <div className="filter-pair">
        {names.map((name, index) => (
          <div key={name}>
            <label htmlFor={`${id}-${name}`}>
              {index === 0 ? "From" : "To"}
            </label>
            <input
              id={`${id}-${name}`}
              name={name}
              type="number"
              inputMode="numeric"
              min={bounds[0]}
              max={bounds[1]}
              defaultValue={values[index] ?? ""}
            />
          </div>
        ))}
      </div>
    </fieldset>
  );
}

function GenreChoices({
  accountId,
  kind,
  chosen,
}: Readonly<{
  accountId: string;
  kind: MediaKind;
  chosen: readonly number[];
}>): ReactNode {
  const genres = useGenres(accountId, kind, true);
  return (
    <fieldset className="filter-field">
      <legend>Genres</legend>
      <p className="field-hint">Titles match every genre you choose.</p>
      <Choices
        name="genres"
        noun="genres"
        chosen={chosen}
        options={genres.data}
        failed={genres.status === "error"}
      />
    </fieldset>
  );
}

type Option = Readonly<{
  id: number;
  name: string;
  logo_path?: string | undefined;
}>;

// Checkboxes drawn as chips. A choice made earlier stays sent while the
// options load or fail, so applying the form never loses it.
function Choices({
  name,
  noun,
  chosen,
  options,
  failed,
}: Readonly<{
  name: string;
  noun: string;
  chosen: readonly number[];
  options: readonly Option[] | undefined;
  failed: boolean;
}>): ReactNode {
  const unlisted = chosen.filter(
    (id) => options?.some((option) => option.id === id) !== true,
  );
  return (
    <>
      {unlisted.map((id) => (
        <input key={id} type="hidden" name={name} value={id} />
      ))}
      {options === undefined ? (
        <AsyncStatus kind={failed ? "alert" : "status"}>
          {failed ? `The ${noun} could not be loaded.` : `Loading ${noun}…`}
        </AsyncStatus>
      ) : (
        <ul className="choice-chips">
          {options.map((option) => (
            <li key={option.id}>
              <label>
                <input
                  type="checkbox"
                  name={name}
                  value={option.id}
                  defaultChecked={chosen.includes(option.id)}
                />
                {option.logo_path === undefined ||
                option.logo_path === "" ? null : (
                  <img
                    src={tmdbImageUrl(option.logo_path, "w92")}
                    alt=""
                    loading="lazy"
                    decoding="async"
                  />
                )}
                <span>{option.name}</span>
              </label>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

function BrandField({
  accountId,
  kind,
  filter,
}: Readonly<{
  accountId: string;
  kind: MediaKind;
  filter: BrowseFilter;
}>): ReactNode {
  const id = useId();
  const movie = kind === "movie";
  const used = movie ? filter.studio : filter.network;
  const brands = movie ? STUDIOS : NETWORKS;
  const usedName = useBrandName(
    accountId,
    movie ? "studios" : "networks",
    used,
  );
  const listed = brands.some((brand) => brand.id === used);
  return (
    <div className="filter-field">
      <label htmlFor={id}>{movie ? "Studio" : "Network"}</label>
      <select
        id={id}
        name={movie ? "studio" : "network"}
        defaultValue={String(used ?? "")}
      >
        <option value="">Any</option>
        {used === undefined || listed ? null : (
          <option value={used}>{usedName ?? "The one in use"}</option>
        )}
        {brands.map((brand) => (
          <option key={brand.id} value={brand.id}>
            {brand.name}
          </option>
        ))}
      </select>
    </div>
  );
}

// The region decides which services exist, so changing it offers that
// region's services and starts their choice again.
function StreamingField({
  accountId,
  kind,
  filter,
}: Readonly<{
  accountId: string;
  kind: MediaKind;
  filter: BrowseFilter;
}>): ReactNode {
  const id = useId();
  const regions = useWatchRegions(accountId);
  const [picked, setPicked] = useState(filter.region);
  const region = picked ?? regions.data?.default_region;
  const services = useWatchProviders(accountId, kind, picked);
  const initial = filter.region ?? regions.data?.default_region;
  return (
    <fieldset className="filter-field">
      <legend>Streaming on</legend>
      <label htmlFor={id}>Country</label>
      <select
        id={id}
        name="region"
        value={region ?? ""}
        disabled={regions.data === undefined}
        onChange={(event) => {
          setPicked(event.currentTarget.value);
        }}
      >
        {(regions.data?.items ?? []).map((item) => (
          <option key={item.code} value={item.code}>
            {item.name}
          </option>
        ))}
      </select>
      <div className="filter-services">
        <Choices
          key={region}
          name="providers"
          noun="streaming services"
          chosen={region === initial ? filter.providers : []}
          options={services.data?.items}
          failed={services.status === "error"}
        />
      </div>
      <JustWatchCredit />
    </fieldset>
  );
}

// TMDB's terms ask for this credit wherever its streaming data shows.
export function JustWatchCredit(): ReactNode {
  return (
    <p className="field-hint">
      Streaming data by{" "}
      <a
        href="https://www.justwatch.com"
        target="_blank"
        rel="noopener noreferrer"
      >
        JustWatch
      </a>
      .
    </p>
  );
}
