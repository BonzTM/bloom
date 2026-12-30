import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import {
  formatCount,
  formatDuration,
} from "../../../components/charts/chart-data.js";
import { itemPath } from "../../catalog/components/catalog-format.js";
import { MAX_STATS_USERS, type StatsUser } from "../api/stats-schemas.js";
import { activityHref } from "./activity-filter-url.js";
import {
  sortPeople,
  type PeopleSort,
  type PeopleSortKey,
} from "./people-sort.js";
import { ManagePersonLink } from "../../people/components/manage-person-link.js";
import { userStatsPath } from "./stats-panels.js";

const COLUMNS: readonly (readonly [PeopleSortKey, string])[] = [
  ["name", "Person"],
  ["server", "Server"],
  ["plays", "Plays"],
  ["time", "Watch time"],
  ["seen", "Last watch"],
  ["client", "Last client"],
  ["title", "Last title"],
];

// Everyone with a watch in the window, sortable by every column. The person
// opens their statistics, the client their history on it, the title its page.
export function PeopleTable({
  people,
  manage = false,
}: Readonly<{
  people: readonly StatsUser[];
  // Adds the way to each person's access, for a viewer who may manage it.
  manage?: boolean;
}>): ReactNode {
  const [sort, setSort] = useState<PeopleSort>({ key: "time", up: false });
  if (people.length === 0) {
    return <p>Nobody watched anything in this window.</p>;
  }
  return (
    <>
      {people.length >= MAX_STATS_USERS ? (
        <p className="section-intro">
          Only the {formatCount(MAX_STATS_USERS)} people with the most plays are
          listed.
        </p>
      ) : null}
      <div
        className="table-scroll"
        role="region"
        aria-label="People table"
        tabIndex={0}
      >
        <table>
          <caption>Everyone with a watch in this window</caption>
          <thead>
            <tr>
              {COLUMNS.map(([key, label]) => (
                <SortHeader
                  key={key}
                  label={label}
                  sorted={sort.key === key ? sort.up : undefined}
                  onSort={() => {
                    setSort((now) => nextSort(now, key));
                  }}
                />
              ))}
              {manage ? <th scope="col">Access</th> : null}
            </tr>
          </thead>
          <tbody>
            {sortPeople(people, sort).map((person) => (
              <PersonRow
                key={`${person.media_server_id}/${person.media_user_id}`}
                person={person}
                manage={manage}
              />
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

// Names start from A, numbers and dates from the largest.
function nextSort(now: PeopleSort, key: PeopleSortKey): PeopleSort {
  if (now.key === key) {
    return { key, up: !now.up };
  }
  return { key, up: !["plays", "time", "seen"].includes(key) };
}

function SortHeader({
  label,
  sorted,
  onSort,
}: Readonly<{
  label: string;
  sorted: boolean | undefined;
  onSort: () => void;
}>): ReactNode {
  return (
    <th
      scope="col"
      aria-sort={
        sorted === undefined ? "none" : sorted ? "ascending" : "descending"
      }
    >
      <button type="button" className="sort-button" onClick={onSort}>
        {label}
        <span aria-hidden="true">
          {sorted === undefined ? "" : sorted ? " ↑" : " ↓"}
        </span>
      </button>
    </th>
  );
}

function PersonRow({
  person,
  manage,
}: Readonly<{ person: StatsUser; manage: boolean }>): ReactNode {
  const title =
    person.last_series_name === ""
      ? person.last_item_name || person.last_item_id
      : `${person.last_series_name} · ${person.last_item_name}`;
  return (
    <tr>
      <th scope="row">
        <Link to={userStatsPath(person.media_server_id, person.media_user_id)}>
          {person.username || person.media_user_id}
        </Link>
      </th>
      <td>{person.media_server_name}</td>
      <td>{formatCount(person.plays)}</td>
      <td>{formatDuration(person.watch_seconds)}</td>
      <td>
        <time dateTime={person.last_watched_at}>
          {person.last_watched_at.slice(0, 16).replace("T", " ")}
        </time>
      </td>
      <td>
        {person.last_client === "" ? null : (
          <Link
            to={activityHref({
              mediaServerId: person.media_server_id,
              mediaUserId: person.media_user_id,
              client: person.last_client,
            })}
          >
            {person.last_client}
          </Link>
        )}
      </td>
      <td>
        <Link to={itemPath(person.media_server_id, person.last_item_id)}>
          {title}
        </Link>
      </td>
      {manage ? (
        <td>
          <ManagePersonLink
            serverId={person.media_server_id}
            personId={person.media_user_id}
            name={person.username || person.media_user_id}
          />
        </td>
      ) : null}
    </tr>
  );
}
