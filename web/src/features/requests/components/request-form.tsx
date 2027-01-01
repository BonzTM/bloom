import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { FieldError, fieldErrorId } from "../../auth/components/field-error.js";
import {
  createMediaRequestSchema,
  type CreateMediaRequest,
  type MetadataSeason,
  type MetadataTitle,
} from "../api/metadata-schemas.js";
import type {
  RequestAllowance,
  RequestProfile,
} from "../api/requests-schemas.js";
import { defaultProfileId } from "./default-profile.js";
import { MyRequestsLink } from "./my-requests-link.js";
import { QuotaHint } from "./quota-hint.js";
import { describeCreateError } from "./request-errors.js";
import { SeasonFacts } from "./season-list.js";
import { canRequestSeason } from "./season-status.js";

type RequestFormProps = Readonly<{
  title: MetadataTitle;
  // Seasons a series offers; undefined for a movie.
  seasons: readonly MetadataSeason[] | undefined;
  // Profiles that can still do something for the title.
  profiles: readonly RequestProfile[];
  // Whether TMDB marks the title as anime.
  anime: boolean;
  allowance: RequestAllowance | undefined;
  // Whether asking is the page's main action, or watching is.
  primary: boolean;
  pending: boolean;
  serverError: unknown;
  onSubmit: (input: CreateMediaRequest) => void;
}>;

type Field = "profile_id" | "seasons";

type FieldErrors = Partial<Record<Field, string>>;

// The choices live in state because they depend on each other: a profile
// that keeps a separate copy may ask for seasons the library already has. A
// rejected submit never loses them.
export function RequestForm({
  title,
  seasons,
  profiles,
  anime,
  allowance,
  primary,
  pending,
  serverError,
  onSubmit,
}: RequestFormProps): ReactNode {
  const formId = useId();
  const summaryRef = useRef<HTMLParagraphElement>(null);
  const profileRef = useRef<HTMLSelectElement>(null);
  const seasonsRef = useRef<HTMLInputElement>(null);
  const [errors, setErrors] = useState<FieldErrors>({});
  const [profileId, setProfileId] = useState(() =>
    defaultProfileId(profiles, anime),
  );
  const [chosen, setChosen] = useState<ReadonlySet<number>>(new Set());
  const summary = describeCreateError(serverError);
  // Before a profile is chosen, a season is offered when any of them can ask
  // for it.
  const asking = profiles.filter(
    (profile) => profileId === "" || profile.id === profileId,
  );
  const choices = (seasons ?? []).map((season) => ({
    season,
    enabled: asking.some((profile) => canRequestSeason(profile, season)),
  }));
  const selected = choices
    .filter(({ season, enabled }) => enabled && chosen.has(season.number))
    .map(({ season }) => season.number);

  useEffect(() => {
    if (summary !== undefined) {
      summaryRef.current?.focus();
    }
  }, [summary]);

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>): void {
    event.preventDefault();
    if (pending) {
      return;
    }
    const result = readInput(title, profileId, selected);
    if (result.errors !== undefined) {
      setErrors(result.errors);
      (result.errors.profile_id === undefined
        ? seasonsRef
        : profileRef
      ).current?.focus();
      return;
    }
    setErrors({});
    onSubmit(result.input);
  }

  const summaryId = `${formId}-summary`;
  return (
    <form
      onSubmit={handleSubmit}
      aria-label={`Request ${title.title}`}
      noValidate
      aria-busy={pending}
      aria-describedby={summary === undefined ? undefined : summaryId}
    >
      {summary === undefined ? null : (
        <p id={summaryId} role="alert" tabIndex={-1} ref={summaryRef}>
          {summary}
          {isQuota(serverError) ? (
            <>
              {" "}
              <MyRequestsLink />
            </>
          ) : null}
        </p>
      )}
      <ProfileField
        formId={formId}
        choices={profiles}
        value={profileId}
        onChange={setProfileId}
        error={errors.profile_id}
        selectRef={profileRef}
      />
      {seasons === undefined ? null : (
        <SeasonsField
          formId={formId}
          choices={choices}
          selected={selected}
          onChange={setChosen}
          error={errors.seasons}
          inputRef={seasonsRef}
        />
      )}
      <QuotaHint kind={title.kind} allowance={allowance} />
      <button
        type="submit"
        className={primary ? "btn-primary" : undefined}
        disabled={pending}
      >
        {pending ? "Requesting…" : "Request"}
      </button>
      <p role="status">{pending ? "Sending your request." : ""}</p>
    </form>
  );
}

function isQuota(error: unknown): boolean {
  return (
    typeof error === "object" &&
    error !== null &&
    "code" in error &&
    error.code === "request_quota_exceeded"
  );
}

type ReadResult =
  | Readonly<{ input: CreateMediaRequest; errors?: undefined }>
  | Readonly<{ input?: undefined; errors: FieldErrors }>;

function readInput(
  title: MetadataTitle,
  profileId: string,
  seasons: readonly number[],
): ReadResult {
  const errors: FieldErrors = {};
  if (profileId === "") {
    errors.profile_id = "Choose a profile for this request.";
  }
  if (title.kind === "series" && seasons.length === 0) {
    errors.seasons = "Choose at least one season.";
  }
  if (Object.keys(errors).length > 0) {
    return { errors };
  }
  const parsed = createMediaRequestSchema.safeParse({
    kind: title.kind,
    provider_id: title.provider_id,
    profile_id: profileId,
    seasons: title.kind === "movie" ? [] : [...seasons].sort((a, b) => a - b),
  });
  if (!parsed.success) {
    return { errors: { seasons: "Choose valid seasons." } };
  }
  return { input: parsed.data };
}

function ProfileField({
  formId,
  choices,
  value,
  onChange,
  error,
  selectRef,
}: Readonly<{
  formId: string;
  choices: readonly RequestProfile[];
  value: string;
  onChange: (value: string) => void;
  error: string | undefined;
  selectRef: React.RefObject<HTMLSelectElement | null>;
}>): ReactNode {
  const id = `${formId}-profile_id`;
  return (
    <div>
      <label htmlFor={id}>Profile</label>
      <select
        ref={selectRef}
        id={id}
        name="profile_id"
        required
        value={value}
        onChange={(event) => {
          onChange(event.target.value);
        }}
        aria-invalid={error !== undefined}
        aria-describedby={fieldErrorId(formId, "profile_id")}
      >
        {choices.length === 1 ? null : (
          <option value="">Choose a profile</option>
        )}
        {choices.map((profile) => (
          <option key={profile.id} value={profile.id}>
            {profile.name}
          </option>
        ))}
      </select>
      <FieldError formId={formId} field="profile_id" message={error} />
    </div>
  );
}

type SeasonChoice = Readonly<{ season: MetadataSeason; enabled: boolean }>;

function SeasonsField({
  formId,
  choices,
  selected,
  onChange,
  error,
  inputRef,
}: Readonly<{
  formId: string;
  choices: readonly SeasonChoice[];
  selected: readonly number[];
  onChange: (value: ReadonlySet<number>) => void;
  error: string | undefined;
  inputRef: React.RefObject<HTMLInputElement | null>;
}>): ReactNode {
  const firstEnabled = choices.find((choice) => choice.enabled)?.season.number;
  // A season that has not aired can be asked for, but it is not missing.
  const missing = choices
    .filter(({ season, enabled }) => enabled && season.episodes_aired > 0)
    .map(({ season }) => season.number);
  return (
    <fieldset
      className="checkbox-group season-choices"
      aria-invalid={error !== undefined}
      aria-describedby={fieldErrorId(formId, "seasons")}
    >
      <legend>Seasons</legend>
      {missing.length > 1 ? (
        <AllMissing
          id={`${formId}-all-missing`}
          missing={missing}
          selected={selected}
          onChange={onChange}
        />
      ) : null}
      {choices.map(({ season, enabled }) => {
        const id = `${formId}-season-${String(season.number)}`;
        return (
          <div key={season.number} className="checkbox-field">
            <label htmlFor={id}>
              <input
                ref={season.number === firstEnabled ? inputRef : undefined}
                id={id}
                name="seasons"
                type="checkbox"
                value={season.number}
                disabled={!enabled}
                checked={selected.includes(season.number)}
                onChange={(event) => {
                  const next = new Set(selected);
                  if (event.target.checked) {
                    next.add(season.number);
                  } else {
                    next.delete(season.number);
                  }
                  onChange(next);
                }}
              />{" "}
              <SeasonFacts season={season} />
            </label>
          </div>
        );
      })}
      <FieldError formId={formId} field="seasons" message={error} />
    </fieldset>
  );
}

function AllMissing({
  id,
  missing,
  selected,
  onChange,
}: Readonly<{
  id: string;
  missing: readonly number[];
  selected: readonly number[];
  onChange: (value: ReadonlySet<number>) => void;
}>): ReactNode {
  const all = missing.every((number) => selected.includes(number));
  return (
    <div className="checkbox-field season-all">
      <label htmlFor={id}>
        <input
          id={id}
          type="checkbox"
          checked={all}
          onChange={() => {
            const rest = selected.filter((number) => !missing.includes(number));
            onChange(new Set(all ? rest : [...rest, ...missing]));
          }}
        />{" "}
        All missing seasons
      </label>
    </div>
  );
}
