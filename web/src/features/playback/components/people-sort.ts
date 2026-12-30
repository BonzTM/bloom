import type { StatsUser } from "../api/stats-schemas.js";

export type PeopleSortKey =
  "name" | "server" | "plays" | "time" | "seen" | "client" | "title";

export type PeopleSort = Readonly<{ key: PeopleSortKey; up: boolean }>;

const VALUES: Readonly<
  Record<PeopleSortKey, (person: StatsUser) => string | number>
> = {
  name: (person) => person.username || person.media_user_id,
  server: (person) => person.media_server_name,
  plays: (person) => person.plays,
  time: (person) => person.watch_seconds,
  seen: (person) => Date.parse(person.last_watched_at),
  client: (person) => person.last_client,
  title: (person) => person.last_series_name || person.last_item_name,
};

// Equal rows fall back to the person's name, always from A, so the order is
// the same on every render.
export function sortPeople(
  people: readonly StatsUser[],
  sort: PeopleSort,
): readonly StatsUser[] {
  const value = VALUES[sort.key];
  const direction = sort.up ? 1 : -1;
  return [...people].sort(
    (a, b) =>
      direction * compare(value(a), value(b)) ||
      compare(VALUES.name(a), VALUES.name(b)) ||
      compare(a.media_server_id, b.media_server_id),
  );
}

function compare(a: string | number, b: string | number): number {
  return typeof a === "number" && typeof b === "number"
    ? a - b
    : String(a).localeCompare(String(b), "en", { sensitivity: "base" });
}
