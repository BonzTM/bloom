import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { Link } from "react-router-dom";
import {
  activityFilterSchema,
  importSourceSchema,
  playbackSourceSchema,
  playMethodSchema,
  type ActivityFilter,
} from "../api/playback-schemas.js";
import {
  activityFacts,
  importSourceLabel,
  sourceLabel,
} from "./activity-facts.js";
import {
  chosenValue,
  resolveScope,
  scopedValue,
  type FilterOptions,
  type ScopedChoice,
  type ScopedSelection,
} from "./activity-filter-options.js";
import {
  activityHref,
  dayToInstant,
  instantToDay,
  readFilter,
  withoutFilter,
  writeFilter,
} from "./activity-filter-url.js";
import {
  KNOWN_TRANSCODE_REASONS,
  transcodeReasonText,
} from "./transcode-reasons.js";
import { playMethodLabel } from "./watch-format.js";

type FiltersProps = Readonly<{
  filter: ActivityFilter;
  options: FilterOptions;
  onChange: (next: ActivityFilter) => void;
}>;

// The filter bar: title, person, and library in view, the rest behind "More
// filters", and one removable chip for each filter in force.
export function ActivityFilters(props: FiltersProps): ReactNode {
  return (
    <>
      <FilterForm key={JSON.stringify(props.filter)} {...props} />
      <FilterChips filter={props.filter} options={props.options} />
    </>
  );
}

function FilterChips({
  filter,
  options,
}: Readonly<{ filter: ActivityFilter; options: FilterOptions }>): ReactNode {
  const facts = activityFacts(filter, options);
  if (facts.length === 0) {
    return null;
  }
  return (
    <ul className="activity-chips" aria-label="Active filters">
      {facts.map((fact) => (
        <li key={fact.key}>
          <Link
            to={activityHref(withoutFilter(filter, fact.key))}
            className="activity-chip"
          >
            <span className="visually-hidden">Remove filter </span>
            {fact.label}: {fact.value}
            <span aria-hidden="true"> ×</span>
          </Link>
        </li>
      ))}
      <li>
        <Link to={activityHref({})}>Clear all</Link>
      </li>
    </ul>
  );
}

function text(value: FormDataEntryValue | null): string {
  return typeof value === "string" ? value.trim() : "";
}

function dayOrEmpty(day: string, endOfDay: boolean): string {
  return day === "" ? "" : dayToInstant(day, endOfDay);
}

type Draft = Readonly<Record<keyof ActivityFilter, string>>;

// Reads the submitted fields; days become instants and the person and
// library settle on one server here.
function readDraft(form: HTMLFormElement, previous: ScopedSelection): Draft {
  const data = new FormData(form);
  const scope = resolveScope(
    {
      server: text(data.get("server")),
      person: text(data.get("person")),
      library: text(data.get("library")),
    },
    previous,
  );
  return {
    mediaServerId: scope.mediaServerId ?? "",
    mediaUserId: scope.mediaUserId ?? "",
    libraryId: scope.libraryId ?? "",
    q: text(data.get("q")),
    client: text(data.get("client")),
    deviceId: text(data.get("device")),
    itemType: text(data.get("type")),
    playMethod: text(data.get("method")),
    transcodeReason: text(data.get("reason")),
    source: text(data.get("source")),
    importSource: text(data.get("import")),
    startedAfter: dayOrEmpty(text(data.get("after")), false),
    startedBefore: dayOrEmpty(text(data.get("before")), true),
  };
}

function FilterForm({ filter, options, onChange }: FiltersProps): ReactNode {
  const id = useId();
  const [problem, setProblem] = useState("");
  const chosen: ScopedSelection = {
    server: filter.mediaServerId ?? "",
    person: chosenValue(
      options.people,
      filter.mediaServerId,
      filter.mediaUserId,
    ),
    library: chosenValue(
      options.libraries,
      filter.mediaServerId,
      filter.libraryId,
    ),
  };
  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    const draft = readDraft(event.currentTarget, chosen);
    const found = describeProblem(draft);
    setProblem(found);
    if (found === "") {
      onChange(
        readFilter(new URLSearchParams(writeFilter(draft as ActivityFilter))),
      );
    }
  }
  return (
    <form
      className="activity-filters"
      aria-label="Filter activity"
      onSubmit={handleSubmit}
      noValidate
    >
      <div>
        <label htmlFor={`${id}-q`}>Title contains</label>
        <input
          id={`${id}-q`}
          name="q"
          type="search"
          maxLength={128}
          defaultValue={filter.q ?? ""}
        />
      </div>
      <ChoiceSelect
        name="person"
        label="Person"
        any="Everyone"
        value={chosen.person}
        options={scopedOptions(options.people, options)}
      />
      <ChoiceSelect
        name="library"
        label="Library"
        any="All libraries"
        value={chosen.library}
        options={scopedOptions(options.libraries, options)}
      />
      <div className="form-actions">
        <button type="submit" className="btn-primary">
          Apply filters
        </button>
      </div>
      <MoreFilters filter={filter} options={options} />
      <p role="alert" className="field-error activity-filters-error">
        {problem}
      </p>
    </form>
  );
}

// Fields inside a closed disclosure still submit, so nothing chosen here is
// lost while it is folded away.
function MoreFilters({
  filter,
  options,
}: Readonly<{ filter: ActivityFilter; options: FilterOptions }>): ReactNode {
  const id = useId();
  return (
    <details className="activity-filters-more">
      <summary>More filters</summary>
      <div className="activity-filters-more-grid">
        <DayField
          name="after"
          label="From day"
          value={instantToDay(filter.startedAfter, false)}
        />
        <DayField
          name="before"
          label="To day"
          value={instantToDay(filter.startedBefore, true)}
        />
        <ChoiceSelect
          name="server"
          label="Server"
          any="All servers"
          value={filter.mediaServerId}
          options={options.servers.map((server) => [server.id, server.name])}
        />
        <div>
          <label htmlFor={`${id}-client`}>Client</label>
          <input
            id={`${id}-client`}
            name="client"
            maxLength={128}
            list={`${id}-clients`}
            defaultValue={filter.client ?? ""}
            aria-describedby={`${id}-client-hint`}
          />
          <datalist id={`${id}-clients`}>
            {options.clients.map((client) => (
              <option key={client} value={client} />
            ))}
          </datalist>
          <p id={`${id}-client-hint`} className="field-hint">
            The app's exact name.
          </p>
        </div>
        <ChoiceSelect
          name="device"
          label="Device"
          any="Any"
          value={filter.deviceId}
          options={options.devices.map((device) => [device.id, device.name])}
        />
        <ChoiceSelect
          name="type"
          label="Type"
          any="Any"
          value={filter.itemType}
          options={options.itemTypes.map((type) => [type, type])}
        />
        <ChoiceSelect
          name="method"
          label="Delivery"
          any="Any"
          value={filter.playMethod}
          options={playMethodSchema.options.map((o) => [o, playMethodLabel(o)])}
        />
        <ChoiceSelect
          name="reason"
          label="Transcode reason"
          any="Any"
          value={filter.transcodeReason}
          options={reasonOptions(filter.transcodeReason)}
        />
        <ChoiceSelect
          name="source"
          label="Source"
          any="Any"
          value={filter.source}
          options={playbackSourceSchema.options.map((o) => [o, sourceLabel(o)])}
        />
        <ChoiceSelect
          name="import"
          label="Imported from"
          any="Any"
          value={filter.importSource}
          options={importSourceSchema.options.map((o) => [
            o,
            importSourceLabel(o),
          ])}
        />
      </div>
    </details>
  );
}

type Option = readonly [string, string];

function reasonOptions(chosen: string | undefined): readonly Option[] {
  const codes =
    chosen === undefined || KNOWN_TRANSCODE_REASONS.includes(chosen)
      ? KNOWN_TRANSCODE_REASONS
      : [chosen, ...KNOWN_TRANSCODE_REASONS];
  return codes.map((code) => [code, transcodeReasonText(code)]);
}

// The same name can live on two servers; the server is named when it does.
function scopedOptions(
  choices: readonly ScopedChoice[],
  options: FilterOptions,
): readonly Option[] {
  return choices.map((choice) => {
    const shared = choices.some(
      (other) =>
        other.name === choice.name && other.serverId !== choice.serverId,
    );
    const server = options.servers.find((s) => s.id === choice.serverId)?.name;
    return [
      scopedValue(choice.serverId, choice.id),
      shared && server !== undefined
        ? `${choice.name} (${server})`
        : choice.name,
    ];
  });
}

function ChoiceSelect({
  name,
  label,
  any,
  value,
  options,
}: Readonly<{
  name: string;
  label: string;
  any: string;
  value: string | undefined;
  options: readonly Option[];
}>): ReactNode {
  const id = useId();
  return (
    <div>
      <label htmlFor={id}>{label}</label>
      <select id={id} name={name} defaultValue={value ?? ""}>
        <option value="">{any}</option>
        {options.map(([option, optionText]) => (
          <option key={option} value={option}>
            {optionText}
          </option>
        ))}
      </select>
    </div>
  );
}

function DayField({
  name,
  label,
  value,
}: Readonly<{ name: string; label: string; value: string }>): ReactNode {
  const id = useId();
  return (
    <div>
      <label htmlFor={id}>{label}</label>
      <input id={id} name={name} type="date" defaultValue={value} />
    </div>
  );
}

function tooLong(value: string): boolean {
  return new TextEncoder().encode(value).length > 128;
}

function badInstant(key: "startedAfter" | "startedBefore", draft: Draft) {
  return (
    draft[key] !== "" &&
    !activityFilterSchema.safeParse({ [key]: draft[key] }).success
  );
}

// The draft is checked before it reaches the address so a search too long
// for the server or a range that ends before it starts is explained here.
function describeProblem(draft: Draft): string {
  if (tooLong(draft.q)) {
    return "The title search must be at most 128 bytes.";
  }
  if (tooLong(draft.client)) {
    return "The client name must be at most 128 bytes.";
  }
  if (badInstant("startedAfter", draft) || badInstant("startedBefore", draft)) {
    return "Enter each day as a calendar date.";
  }
  if (
    draft.startedAfter !== "" &&
    draft.startedBefore !== "" &&
    draft.startedBefore <= draft.startedAfter
  ) {
    return "The last day must not be before the first day.";
  }
  return "";
}
