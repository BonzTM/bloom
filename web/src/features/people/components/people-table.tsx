import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { userStatsPath } from "../../playback/components/stats-panels.js";
import type { PeopleServer, Person } from "../api/people-schemas.js";
import {
  formatDay,
  lastSeenLabel,
  libraryAccessLabel,
} from "./people-format.js";

export type PersonRow = Readonly<{ server: PeopleServer; person: Person }>;

type PeopleTableProps = Readonly<{
  rows: readonly PersonRow[];
  showServer: boolean;
  showStats: boolean;
  now: Date;
}>;

export function PeopleTable({
  rows,
  showServer,
  showStats,
  now,
}: PeopleTableProps): ReactNode {
  return (
    <div
      className="table-scroll"
      role="region"
      aria-label="People table"
      tabIndex={0}
    >
      <table className="people-table">
        <caption>People, ordered by name</caption>
        <thead>
          <tr>
            <th scope="col">Name</th>
            {showServer ? <th scope="col">Server</th> : null}
            <th scope="col">State</th>
            <th scope="col">Last seen</th>
            <th scope="col">Libraries</th>
            <th scope="col">Bloom account</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(({ server, person }) => (
            <tr key={`${server.id}:${person.id}`}>
              <th scope="row">
                <span className="account-cell">
                  <span className="avatar avatar-small" aria-hidden="true">
                    {person.name.slice(0, 1).toUpperCase()}
                  </span>
                  {showStats ? (
                    <Link to={userStatsPath(server.id, person.id)}>
                      {person.name}
                    </Link>
                  ) : (
                    person.name
                  )}
                </span>
              </th>
              {showServer ? <td>{server.name}</td> : null}
              <td>
                <PersonState person={person} />
              </td>
              <td>
                <LastSeen at={person.last_seen_at} now={now} />
              </td>
              <td>{libraryAccessLabel(person.library_access)}</td>
              <td>
                {person.account === undefined ? (
                  "None"
                ) : (
                  <Link
                    to={`/admin/accounts/${encodeURIComponent(person.account.id)}`}
                  >
                    {person.account.username}
                  </Link>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function PersonState({
  person,
}: Readonly<{ person: Person }>): ReactNode {
  return (
    <span className="row-actions">
      {person.administrator ? (
        <span className="badge badge-info">Administrator</span>
      ) : null}
      {person.disabled ? (
        <span className="badge badge-danger">Disabled</span>
      ) : person.administrator ? null : (
        <span className="badge badge-success">Enabled</span>
      )}
    </span>
  );
}

export function LastSeen({
  at,
  now,
}: Readonly<{ at: string | undefined; now: Date }>): ReactNode {
  const label = lastSeenLabel(at, now);
  return at === undefined ? (
    label
  ) : (
    <time dateTime={at} title={formatDay(at)}>
      {label}
    </time>
  );
}
