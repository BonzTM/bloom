import { useId, useState, type ReactNode, type SyntheticEvent } from "react";
import { Link } from "react-router-dom";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import {
  MAX_NUMBER,
  MAX_TEXT_BYTES,
  type ReleaseQuery,
} from "../api/release-schemas.js";
import { describeQuery, textBytes } from "./release-format.js";

type Field = "text" | "season" | "episode";
type Errors = Readonly<Partial<Record<Field, string>>>;

// What the form asks for, or what is wrong with it.
function readNumber(
  data: FormData,
  field: "season" | "episode",
): number | "invalid" | undefined {
  const text = data.get(field);
  if (typeof text !== "string" || text.trim() === "") {
    return undefined;
  }
  const value = Number(text);
  return /^[0-9]+$/u.test(text.trim()) && value <= MAX_NUMBER
    ? value
    : "invalid";
}

function readTitle(
  data: FormData,
  title: ReleaseQuery,
): Readonly<{ query: ReleaseQuery }> | Readonly<{ errors: Errors }> {
  if (title.kind !== "series") {
    return { query: title };
  }
  const season = readNumber(data, "season");
  const episode = readNumber(data, "episode");
  if (season === "invalid") {
    return { errors: { season: "Enter a whole number, or nothing." } };
  }
  if (episode === "invalid") {
    return { errors: { episode: "Enter a whole number, or nothing." } };
  }
  if (season === undefined && episode !== undefined) {
    return { errors: { season: "Enter the season of this episode." } };
  }
  return { query: { ...title, season, episode } };
}

function readText(
  data: FormData,
): Readonly<{ query: ReleaseQuery }> | Readonly<{ errors: Errors }> {
  const value = data.get("text");
  const text = typeof value === "string" ? value.trim() : "";
  if (text === "") {
    return { errors: { text: "Enter what you look for." } };
  }
  return textBytes(text) > MAX_TEXT_BYTES
    ? { errors: { text: "This is too long. Shorten it." } }
    : { query: { kind: "text", text } };
}

// Looks for a text, or for the title of a title page. The page mounts a new one for each
// thing to start from, so the browser keeps what was typed.
export function ReleaseSearchForm({
  from,
  pending,
  failure,
  onSearch,
}: Readonly<{
  from: ReleaseQuery | undefined;
  pending: boolean;
  failure: string | undefined;
  onSearch: (query: ReleaseQuery) => void;
}>): ReactNode {
  const formId = useId();
  const [errors, setErrors] = useState<Errors>({});
  const title = from === undefined || from.kind === "text" ? undefined : from;

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const data = new FormData(event.currentTarget);
    const result =
      title === undefined ? readText(data) : readTitle(data, title);
    if ("query" in result) {
      setErrors({});
      onSearch(result.query);
      return;
    }
    setErrors(result.errors);
    const [first] = Object.keys(result.errors);
    const field =
      first === undefined
        ? null
        : event.currentTarget.elements.namedItem(first);
    if (field instanceof HTMLElement) {
      field.focus();
    }
  }

  const field = (name: Field) => ({
    id: `${formId}-${name}`,
    name,
    "aria-invalid": errors[name] !== undefined,
    "aria-describedby": fieldErrorId(formId, name),
  });
  return (
    <form
      role="search"
      aria-label="Find releases"
      className="release-search"
      onSubmit={handleSubmit}
      noValidate
      aria-busy={pending}
    >
      {failure === undefined ? null : <p role="alert">{failure}</p>}
      {title === undefined ? (
        <div className="release-search-text">
          <label htmlFor={`${formId}-text`}>Search for</label>
          <input
            {...field("text")}
            type="search"
            autoComplete="off"
            defaultValue={from?.text}
          />
          <FieldError formId={formId} field="text" message={errors.text} />
        </div>
      ) : (
        <>
          <p className="release-search-title">
            {title.kind === "movie" ? "Movie: " : "Series: "}
            <strong>
              {describeQuery({
                ...title,
                season: undefined,
                episode: undefined,
              })}
            </strong>{" "}
            <Link to="/releases">Search for something else</Link>
          </p>
          {title.kind === "movie" ? null : (
            <div className="release-search-numbers">
              {(["season", "episode"] as const).map((name) => (
                <div key={name}>
                  <label htmlFor={`${formId}-${name}`}>
                    {name === "season" ? "Season" : "Episode"}
                  </label>
                  <input
                    {...field(name)}
                    type="text"
                    inputMode="numeric"
                    autoComplete="off"
                    placeholder="All"
                    defaultValue={title[name]}
                  />
                  <FieldError
                    formId={formId}
                    field={name}
                    message={errors[name]}
                  />
                </div>
              ))}
            </div>
          )}
        </>
      )}
      <button type="submit" className="btn-primary" aria-disabled={pending}>
        {pending ? "Starting…" : "Search"}
      </button>
    </form>
  );
}
