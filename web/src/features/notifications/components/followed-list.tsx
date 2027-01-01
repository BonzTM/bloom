import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { When } from "../../../components/when.js";
import type { TitleAvailability } from "../../requests/api/metadata-schemas.js";
import { Poster } from "../../requests/components/poster.js";
import {
  kindLabel,
  titleWithYear,
} from "../../requests/components/request-format.js";
import { titlePath } from "../../requests/components/title-grid.js";
import type {
  FollowedMeaning,
  FollowedTitle,
} from "../api/followed-schemas.js";
import type { FollowChange } from "../hooks/followed-queries.js";

const STATES: Readonly<
  Record<TitleAvailability, Readonly<{ label: string; badge: string }>>
> = {
  none: { label: "Not available yet", badge: "badge-neutral" },
  requested: { label: "Requested", badge: "badge-warning" },
  processing: { label: "Processing", badge: "badge-info" },
  partial: { label: "Partially available", badge: "badge-info" },
  available: { label: "Available", badge: "badge-success" },
};

type FollowedListProps = Readonly<{
  items: readonly FollowedTitle[];
  // Title pages and requests need requests.create. Following does not give it.
  canRequest: boolean;
  busy: boolean;
  onChange: (change: FollowChange) => void;
}>;

// The followed titles as cards, newest first.
export function FollowedList({
  items,
  ...actions
}: FollowedListProps): ReactNode {
  return (
    <ul className="request-list" aria-label="Followed titles, newest first">
      {items.map((item) => (
        <FollowedCard
          key={`${item.provider_id}-${item.kind ?? "unknown"}`}
          item={item}
          {...actions}
        />
      ))}
    </ul>
  );
}

type CardProps = Omit<FollowedListProps, "items"> &
  Readonly<{ item: FollowedTitle }>;

function FollowedCard({ item, ...actions }: CardProps): ReactNode {
  const title = item.titles[0];
  if (item.kind === null || title === undefined) {
    return <ChoiceCard item={item} {...actions} />;
  }
  const name = meaningName(title);
  return (
    <li className="request-card">
      <CardPoster title={title} linked={actions.canRequest} />
      <div className="request-card-body">
        <h3>
          <TitleName title={title} linked={actions.canRequest} />
        </h3>
        <TitleState title={title} />
        <p className="row-detail">
          Followed <When at={item.followed_at} />
        </p>
        <div className="followed-actions">
          <RequestLink title={title} allowed={actions.canRequest} />
          <button
            type="button"
            disabled={actions.busy}
            onClick={() => {
              actions.onChange({
                providerId: item.provider_id,
                title: name,
                stop: title.kind,
              });
            }}
          >
            Stop following<span className="visually-hidden"> {name}</span>
          </button>
        </div>
      </div>
    </li>
  );
}

// An entry from before Bloom told movies and series apart. It counts for both
// titles with its number until the person says which one is meant.
function ChoiceCard({
  item,
  canRequest,
  busy,
  onChange,
}: CardProps): ReactNode {
  const named = item.titles.filter((title) => title.title !== "");
  const keep = (titles: readonly FollowedMeaning[]) => {
    onChange({
      providerId: item.provider_id,
      title: titles.map(meaningName).join(" and "),
      keep: titles.map((title) => title.kind),
    });
  };
  // Stopping covers both titles, also when only one of them has a name here.
  const both = `the movie and the series with number ${item.provider_id}`;
  return (
    <li className="request-card followed-choice">
      <h3>Which title do you mean?</h3>
      <p className="row-detail">
        {named.length === 0
          ? "The names could not be loaded. Try again later."
          : "This entry is from an earlier version and does not say whether it is a movie or a series. Until you choose, you get messages for both."}
      </p>
      <ul className="request-list" aria-label={`Choices for ${both}`}>
        {item.titles.map((title) => (
          <li key={title.kind} className="request-card">
            <CardPoster title={title} linked={canRequest} />
            <div className="request-card-body">
              <p>
                <TitleName title={title} linked={canRequest} />
              </p>
              <TitleState title={title} />
              {title.title === "" ? null : (
                <div className="followed-actions">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => {
                      keep([title]);
                    }}
                  >
                    Only the {title.kind}
                    <span className="visually-hidden"> {title.title}</span>
                  </button>
                </div>
              )}
            </div>
          </li>
        ))}
      </ul>
      <div className="followed-actions">
        {named.length === 2 ? (
          <button
            type="button"
            disabled={busy}
            onClick={() => {
              keep(named);
            }}
          >
            Both
            <span className="visually-hidden">
              {" "}
              {named.map(meaningName).join(" and ")}
            </span>
          </button>
        ) : null}
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            onChange({
              providerId: item.provider_id,
              title: both,
              stop: undefined,
            });
          }}
        >
          Stop following both<span className="visually-hidden"> {both}</span>
        </button>
      </div>
    </li>
  );
}

// "Heat (1995)", or "Movie 949" while the name could not be read.
function meaningName(title: FollowedMeaning): string {
  return title.title === ""
    ? `${kindLabel(title.kind)} ${title.provider_id}`
    : titleWithYear(title);
}

type LinkedTitle = Readonly<{ title: FollowedMeaning; linked: boolean }>;

function CardPoster({ title, linked }: LinkedTitle): ReactNode {
  const poster = (
    <Poster
      posterPath={title.poster_path}
      title={meaningName(title)}
      size="w342"
    />
  );
  // The name beside it is the link that people and screen readers use.
  return linked ? (
    <Link
      to={titlePath(title)}
      className="request-card-poster"
      tabIndex={-1}
      aria-hidden="true"
    >
      {poster}
    </Link>
  ) : (
    <span className="request-card-poster">{poster}</span>
  );
}

function TitleName({ title, linked }: LinkedTitle): ReactNode {
  const name = meaningName(title);
  return linked ? <Link to={titlePath(title)}>{name}</Link> : name;
}

function TitleState({
  title,
}: Readonly<{ title: FollowedMeaning }>): ReactNode {
  const state = STATES[title.availability];
  return (
    <>
      {title.title === "" ? (
        <p className="row-detail">The name could not be loaded.</p>
      ) : null}
      <p>
        {kindLabel(title.kind)}{" "}
        <span className={`badge ${state.badge}`}>{state.label}</span>
      </p>
    </>
  );
}

// Asking happens on the title's page, which knows the profiles and seasons.
// What is there or on its way does not need it.
function RequestLink({
  title,
  allowed,
}: Readonly<{ title: FollowedMeaning; allowed: boolean }>): ReactNode {
  const missing =
    title.availability === "none" || title.availability === "partial";
  if (!allowed || !missing) {
    return null;
  }
  return (
    <Link to={titlePath(title)} className="btn">
      Request<span className="visually-hidden"> {meaningName(title)}</span>
    </Link>
  );
}
