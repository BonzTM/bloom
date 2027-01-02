import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from "react";
import type { AvailableSite } from "../api/indexer-schemas.js";
import { mediaText } from "./indexer-format.js";
import { filterSites, valuesOf, type SiteFilter } from "./site-filter.js";

// The list has about 650 sites. A phone never draws all of them at once.
const STEP = 25;
const ANNOUNCE_AFTER_MS = 600;

const TYPES: Readonly<Record<string, string>> = {
  public: "Public",
  private: "Private",
  "semi-private": "Semi-private",
};

export function SitePicker({
  sites,
  filter,
  onFilter,
  onPick,
  onCancel,
}: Readonly<{
  sites: readonly AvailableSite[];
  // The caller keeps it, so that it is the same after a look at a site.
  filter: SiteFilter;
  onFilter: (filter: SiteFilter) => void;
  onPick: (site: AvailableSite) => void;
  onCancel: () => void;
}>): ReactNode {
  const id = useId();
  const search = useRef<HTMLInputElement>(null);
  const [shown, setShown] = useState(STEP);
  // The first one of the sites that somebody asked for last.
  const firstNew = useRef<HTMLLIElement>(null);
  const found = useMemo(() => filterSites(sites, filter), [sites, filter]);
  const languages = useMemo(() => valuesOf(sites, "language"), [sites]);
  const types = useMemo(() => valuesOf(sites, "type"), [sites]);
  const change = (part: Partial<SiteFilter>) => {
    setShown(STEP);
    onFilter({ ...filter, ...part });
  };
  useEffect(() => {
    search.current?.focus();
  }, []);
  useEffect(() => {
    if (shown > STEP) {
      firstNew.current?.focus();
    }
  }, [shown]);
  return (
    <div className="site-picker">
      <div
        role="search"
        aria-label="Find a site"
        className="site-picker-filter"
      >
        <div>
          <label htmlFor={`${id}-name`}>Name</label>
          <input
            ref={search}
            id={`${id}-name`}
            type="search"
            autoComplete="off"
            value={filter.name}
            onChange={(event) => {
              change({ name: event.target.value });
            }}
          />
        </div>
        <Choice
          id={`${id}-type`}
          label="Kind"
          values={types.map((value) => [value, TYPES[value] ?? value])}
          value={filter.type}
          onChange={(type) => {
            change({ type });
          }}
        />
        <Choice
          id={`${id}-language`}
          label="Language"
          values={languages.map((value) => [value, languageText(value)])}
          value={filter.language}
          onChange={(language) => {
            change({ language });
          }}
        />
        <label className="choice">
          <input
            type="checkbox"
            checked={filter.withProblems}
            onChange={(event) => {
              change({ withProblems: event.target.checked });
            }}
          />{" "}
          Show sites that Bloom cannot use yet
        </label>
      </div>
      <FoundCount count={found.length} />
      <ul aria-label="Sites" className="plain-list site-picker-list">
        {found.slice(0, shown).map((site, index) => (
          <SiteRow
            key={site.id}
            ref={index === shown - STEP ? firstNew : undefined}
            site={site}
            onPick={onPick}
          />
        ))}
      </ul>
      <div className="form-actions">
        {found.length > shown ? (
          <button
            type="button"
            onClick={() => {
              setShown(shown + STEP);
            }}
          >
            Show more sites
          </button>
        ) : null}
        <button type="button" className="btn-ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}

// Everybody sees the number at once. A screen reader hears it when the typing stops.
function FoundCount({ count }: Readonly<{ count: number }>): ReactNode {
  const text =
    count === 0
      ? "No site matches."
      : count === 1
        ? "1 site matches."
        : `${count.toLocaleString("en")} sites match.`;
  const [spoken, setSpoken] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => {
      setSpoken(text);
    }, ANNOUNCE_AFTER_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [text]);
  return (
    <>
      <p aria-hidden="true">{text}</p>
      <p role="status" className="visually-hidden">
        {spoken}
      </p>
    </>
  );
}

function Choice({
  id,
  label,
  values,
  value,
  onChange,
}: Readonly<{
  id: string;
  label: string;
  values: readonly (readonly [string, string])[];
  value: string;
  onChange: (value: string) => void;
}>): ReactNode {
  return (
    <div>
      <label htmlFor={id}>{label}</label>
      <select
        id={id}
        value={value}
        onChange={(event) => {
          onChange(event.target.value);
        }}
      >
        <option value="">All</option>
        {values.map(([one, text]) => (
          <option key={one} value={one}>
            {text}
          </option>
        ))}
      </select>
    </div>
  );
}

function SiteRow({
  ref,
  site,
  onPick,
}: Readonly<{
  ref: Ref<HTMLLIElement> | undefined;
  site: AvailableSite;
  onPick: (site: AvailableSite) => void;
}>): ReactNode {
  const facts = [
    site.type === undefined ? undefined : (TYPES[site.type] ?? site.type),
    site.language === undefined ? undefined : languageText(site.language),
    site.media_kinds.length === 0 ? undefined : mediaText(site),
  ].filter((fact) => fact !== undefined);
  return (
    <li
      ref={ref}
      tabIndex={-1}
      aria-label={site.name}
      className="site-picker-row"
    >
      <div>
        <strong>{site.name}</strong>
        {facts.length === 0 ? null : (
          <span className="row-detail">{facts.join(" · ")}</span>
        )}
        {site.may_need_helper === true ? (
          <span className="row-detail">Can need the bot-check helper.</span>
        ) : null}
        {site.problem === undefined ? null : (
          <span className="row-detail">{site.problem}.</span>
        )}
      </div>
      {site.problem === undefined ? (
        <button
          type="button"
          onClick={() => {
            onPick(site);
          }}
        >
          Choose <span className="visually-hidden">{site.name}</span>
        </button>
      ) : null}
    </li>
  );
}

const names = new Intl.DisplayNames("en", { type: "language" });

function languageText(language: string): string {
  try {
    return names.of(language) ?? language;
  } catch {
    return language; // The file has no valid code.
  }
}
