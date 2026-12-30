import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { formatCalendarDay } from "../../../lib/when.js";
import { browseTitlesPath } from "../api/browse-schemas.js";
import type {
  MetadataCompany,
  MetadataDetails,
  MetadataSeriesFacts,
  MetadataTitle,
  TitleRatings,
} from "../api/metadata-schemas.js";
import {
  countryFlag,
  formatDollars,
  imdbUrl,
  languageName,
  regionName,
  releaseTypeLabel,
  tmdbImageUrl,
  tmdbUrl,
  tmdbWatchUrl,
} from "./detail-format.js";
import { JustWatchCredit } from "./justwatch-credit.js";
import { TitleScores } from "./title-scores.js";

type TitleFactsProps = Readonly<{
  title: Pick<MetadataTitle, "kind" | "provider_id">;
  details: MetadataDetails;
  ratings: TitleRatings | undefined;
}>;

// The side card of facts a Seerr title page shows: the scores, then one
// row per fact TMDB knows, then where it streams and where to read more.
export function TitleFacts({
  title,
  details,
  ratings,
}: TitleFactsProps): ReactNode {
  return (
    <aside className="card title-facts" aria-label="Facts">
      <TitleScores details={details} ratings={ratings} />
      <dl>
        <Fact label="Status">{details.status}</Fact>
        <MovieFacts details={details} />
        {details.series === undefined ? null : (
          <SeriesFacts facts={details.series} />
        )}
        <Fact label="Original language">
          {details.original_language === ""
            ? ""
            : languageLink(title.kind, details.original_language)}
        </Fact>
        <Fact label="Production country">
          {details.production_countries.map((country) => (
            <span key={country.code} className="title-fact-line">
              <span aria-hidden="true">{countryFlag(country.code)} </span>
              {country.name}
            </span>
          ))}
        </Fact>
        <Fact label="Studios">
          {lines(
            details.studios,
            // Only movies can be narrowed to a studio.
            title.kind === "movie"
              ? (studio) => browseTitlesPath("movie", { studio })
              : undefined,
          )}
        </Fact>
      </dl>
      <WatchProviders title={title} details={details} />
      <ExternalLinks title={title} imdbId={details.imdb_id} />
    </aside>
  );
}

function MovieFacts({
  details,
}: Readonly<{ details: MetadataDetails }>): ReactNode {
  return (
    <>
      <Fact label="Release dates">
        {details.release_dates.map((release) => (
          <span key={release.type} className="title-fact-line">
            {formatCalendarDay(release.date)}{" "}
            <span className="title-fact-note">
              ({releaseTypeLabel(release.type)})
            </span>
          </span>
        ))}
      </Fact>
      <Fact label="Revenue">
        {details.revenue > 0 ? formatDollars(details.revenue) : ""}
      </Fact>
      <Fact label="Budget">
        {details.budget > 0 ? formatDollars(details.budget) : ""}
      </Fact>
    </>
  );
}

function SeriesFacts({
  facts,
}: Readonly<{ facts: MetadataSeriesFacts }>): ReactNode {
  const next = facts.next_episode;
  return (
    <>
      <Fact label="Seasons">
        {facts.season_count > 0 ? String(facts.season_count) : ""}
      </Fact>
      <Fact label="Episodes">
        {facts.episode_count > 0 ? String(facts.episode_count) : ""}
      </Fact>
      <Fact label="First aired">
        {facts.first_air_date === undefined
          ? ""
          : formatCalendarDay(facts.first_air_date)}
      </Fact>
      <Fact label="Last aired">
        {facts.last_air_date === undefined
          ? ""
          : formatCalendarDay(facts.last_air_date)}
      </Fact>
      <Fact label="Next episode">
        {next === undefined ? "" : nextEpisodeLabel(next)}
      </Fact>
      <Fact label="Networks">
        {lines(facts.networks, (network) =>
          browseTitlesPath("series", { network }),
        )}
      </Fact>
    </>
  );
}

function nextEpisodeLabel(
  next: NonNullable<MetadataSeriesFacts["next_episode"]>,
): string {
  const code = `S${String(next.season)} E${String(next.episode)}`;
  const day =
    next.air_date === undefined ? "" : `, ${formatCalendarDay(next.air_date)}`;
  return next.name === "" ? `${code}${day}` : `${code} “${next.name}”${day}`;
}

function lines(
  companies: readonly MetadataCompany[],
  pathFor?: (id: number) => string,
): ReactNode[] {
  return companies.map((company) => (
    <span key={company.id} className="title-fact-line">
      {pathFor === undefined ? (
        company.name
      ) : (
        <Link to={pathFor(company.id)}>{company.name}</Link>
      )}
    </span>
  ));
}

// The browse filter takes two-letter codes, which almost every title has.
function languageLink(kind: MetadataTitle["kind"], code: string): ReactNode {
  return code.length === 2 ? (
    <Link to={browseTitlesPath(kind, { language: code })}>
      {languageName(code)}
    </Link>
  ) : (
    languageName(code)
  );
}

// One fact row, or nothing when there is nothing to say.
function Fact({
  label,
  children,
}: Readonly<{ label: string; children: ReactNode }>): ReactNode {
  if (children === "" || (Array.isArray(children) && children.length === 0)) {
    return null;
  }
  return (
    <div className="title-fact">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

// Where the title streams in the server's country. Each service leads to
// everything else it streams there; TMDB's page also lists rent and purchase.
function WatchProviders({
  title,
  details,
}: Readonly<{
  title: Pick<MetadataTitle, "kind" | "provider_id">;
  details: MetadataDetails;
}>): ReactNode {
  const region = details.watch_region;
  const providers = details.watch_providers;
  if (region === undefined) {
    return null;
  }
  return (
    <div className="title-providers">
      <h2>Streaming in {regionName(region)}</h2>
      {providers.length === 0 ? (
        <p className="field-hint">No streaming service has it right now.</p>
      ) : (
        <ul aria-label="Streaming services">
          {providers.map((provider) => (
            <li key={provider.id}>
              <Link
                to={browseTitlesPath(title.kind, {
                  providers: [provider.id],
                  region,
                })}
                title={provider.name}
              >
                {provider.logo_path === "" ? (
                  <span className="badge badge-neutral">{provider.name}</span>
                ) : (
                  <img
                    src={tmdbImageUrl(provider.logo_path, "w92")}
                    alt={provider.name}
                    loading="lazy"
                    decoding="async"
                  />
                )}
              </Link>
            </li>
          ))}
        </ul>
      )}
      <p className="field-hint">
        <a
          href={tmdbWatchUrl(title, region)}
          target="_blank"
          rel="noopener noreferrer"
        >
          All watch options
        </a>
      </p>
      <JustWatchCredit />
    </div>
  );
}

function ExternalLinks({
  title,
  imdbId,
}: Readonly<{
  title: Pick<MetadataTitle, "kind" | "provider_id">;
  imdbId: string;
}>): ReactNode {
  return (
    <p className="title-links">
      <a href={tmdbUrl(title)} target="_blank" rel="noopener noreferrer">
        TMDB
      </a>
      {imdbId === "" ? null : (
        <a href={imdbUrl(imdbId)} target="_blank" rel="noopener noreferrer">
          IMDb
        </a>
      )}
    </p>
  );
}
