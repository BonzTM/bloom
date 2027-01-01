import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { When } from "../../../components/when.js";
import type {
  MetadataDiscoverTitle,
  TitleAvailability,
} from "../../requests/api/metadata-schemas.js";
import { Poster } from "../../requests/components/poster.js";
import {
  kindLabel,
  titleWithYear,
} from "../../requests/components/request-format.js";
import { titlePath } from "../../requests/components/title-grid.js";
import type { FollowedTitle } from "../api/followed-schemas.js";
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
  if (item.kind === null) {
    return <ChoiceCard item={item} {...actions} />;
  }
  const title = item.titles[0];
  // The name is missing when the provider did not answer and Bloom has no copy.
  const name =
    title === undefined
      ? `${kindLabel(item.kind)} ${item.provider_id}`
      : titleWithYear(title);
  return (
    <li className="request-card">
      <CardPoster title={title} name={name} linked={actions.canRequest} />
      <div className="request-card-body">
        <h3>
          <TitleName title={title} name={name} linked={actions.canRequest} />
        </h3>
        {title === undefined ? (
          <p className="row-detail">The name could not be loaded.</p>
        ) : (
          <TitleState title={title} />
        )}
        <p className="row-detail">
          Followed <When at={item.followed_at} />
        </p>
        <div className="followed-actions">
          <RequestLink title={title} allowed={actions.canRequest} />
          <StopButton
            name={name}
            busy={actions.busy}
            onStop={() => {
              actions.onChange({
                providerId: item.provider_id,
                title: name,
                stop: item.kind ?? undefined,
              });
            }}
          />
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
  const names = item.titles.map(titleWithYear).join(" and ");
  const name = names === "" ? `number ${item.provider_id}` : names;
  const keep = (titles: readonly MetadataDiscoverTitle[]) => {
    onChange({
      providerId: item.provider_id,
      title: titles.map(titleWithYear).join(" and "),
      keep: titles.map((title) => title.kind),
    });
  };
  return (
    <li className="request-card followed-choice">
      <h3>Which title do you mean?</h3>
      <p className="row-detail">
        {item.titles.length === 0
          ? "The names could not be loaded. Try again later."
          : "This entry is from an earlier version and does not say whether it is a movie or a series. Until you choose, you get messages for both."}
      </p>
      <ul className="request-list" aria-label={`Choices for ${name}`}>
        {item.titles.map((title) => (
          <li key={title.kind} className="request-card">
            <CardPoster
              title={title}
              name={titleWithYear(title)}
              linked={canRequest}
            />
            <div className="request-card-body">
              <p>
                <TitleName
                  title={title}
                  name={titleWithYear(title)}
                  linked={canRequest}
                />
              </p>
              <TitleState title={title} />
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
            </div>
          </li>
        ))}
      </ul>
      <div className="followed-actions">
        {item.titles.length === 2 ? (
          <button
            type="button"
            disabled={busy}
            onClick={() => {
              keep(item.titles);
            }}
          >
            Both<span className="visually-hidden"> {name}</span>
          </button>
        ) : null}
        <StopButton
          name={name}
          busy={busy}
          onStop={() => {
            onChange({
              providerId: item.provider_id,
              title: name,
              stop: undefined,
            });
          }}
        />
      </div>
    </li>
  );
}

type NamedTitle = Readonly<{
  title: MetadataDiscoverTitle | undefined;
  name: string;
  linked: boolean;
}>;

function CardPoster({ title, name, linked }: NamedTitle): ReactNode {
  const poster = (
    <Poster posterPath={title?.poster_path ?? ""} title={name} size="w342" />
  );
  // The name beside it is the link that people and screen readers use.
  return title !== undefined && linked ? (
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

function TitleName({ title, name, linked }: NamedTitle): ReactNode {
  return title !== undefined && linked ? (
    <Link to={titlePath(title)}>{name}</Link>
  ) : (
    name
  );
}

function TitleState({
  title,
}: Readonly<{ title: MetadataDiscoverTitle }>): ReactNode {
  const state = STATES[title.availability];
  return (
    <p>
      {kindLabel(title.kind)}{" "}
      <span className={`badge ${state.badge}`}>{state.label}</span>
    </p>
  );
}

// Asking happens on the title's page, which knows the profiles and seasons.
// What is there or on its way does not need it.
function RequestLink({
  title,
  allowed,
}: Readonly<{
  title: MetadataDiscoverTitle | undefined;
  allowed: boolean;
}>): ReactNode {
  const missing =
    title?.availability === "none" || title?.availability === "partial";
  if (title === undefined || !allowed || !missing) {
    return null;
  }
  return (
    <Link to={titlePath(title)} className="btn">
      Request<span className="visually-hidden"> {titleWithYear(title)}</span>
    </Link>
  );
}

function StopButton({
  name,
  busy,
  onStop,
}: Readonly<{ name: string; busy: boolean; onStop: () => void }>): ReactNode {
  return (
    <button type="button" disabled={busy} onClick={onStop}>
      Stop following<span className="visually-hidden"> {name}</span>
    </button>
  );
}
