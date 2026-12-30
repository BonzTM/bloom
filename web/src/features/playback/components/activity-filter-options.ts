import type { ActivityFilter, Watch } from "../api/playback-schemas.js";
import type { StatsLibrary, StatsUser } from "../api/stats-schemas.js";

// A choice that belongs to one server: a person or a library.
export type ScopedChoice = Readonly<{
  serverId: string;
  id: string;
  name: string;
}>;

export type Choice = Readonly<{ id: string; name: string }>;

export type FilterOptions = Readonly<{
  servers: readonly Choice[];
  people: readonly ScopedChoice[];
  libraries: readonly ScopedChoice[];
  clients: readonly string[];
  devices: readonly Choice[];
  itemTypes: readonly string[];
}>;

// Everything a filter can be set to that has been seen: the people and
// libraries with recorded watches, and what the loaded rows carry. A value
// already chosen is always offered, so a filtered view never hides it.
export function filterOptions(
  watches: readonly Watch[],
  users: readonly StatsUser[],
  libraries: readonly StatsLibrary[],
  chosen: ActivityFilter,
): FilterOptions {
  return {
    servers: choices(
      watches.map((w) => [w.media_server_id, w.media_server_name]),
      chosen.mediaServerId,
    ),
    people: scoped(
      [
        ...users.map((u) =>
          row(u.media_server_id, u.media_user_id, u.username),
        ),
        ...watches.map((w) =>
          row(w.media_server_id, w.media_user_id, w.username),
        ),
      ],
      chosen.mediaServerId,
      chosen.mediaUserId,
    ),
    libraries: scoped(
      [
        ...libraries.map((l) =>
          row(l.media_server_id, l.library_id, l.library_name),
        ),
        ...watches.map((w) =>
          row(w.media_server_id, w.library_id, w.library_name),
        ),
      ],
      chosen.mediaServerId,
      chosen.libraryId,
    ),
    clients: choices(
      watches.map((w) => [w.client, w.client]),
      chosen.client,
    ).map((choice) => choice.id),
    devices: choices(
      watches.map((w) => [w.device_id, w.device_name]),
      chosen.deviceId,
    ),
    itemTypes: choices(
      [...COMMON_TYPES, ...watches.map((w) => w.item_type)].map((t) => [t, t]),
      chosen.itemType,
    ).map((choice) => choice.id),
  };
}

const COMMON_TYPES = ["Movie", "Episode", "Audio", "MusicVideo"] as const;

function row(serverId: string, id: string, name: string): ScopedChoice {
  return { serverId, id, name: name === "" ? id : name };
}

function choices(
  pairs: readonly (readonly [string, string])[],
  chosen: string | undefined,
): readonly Choice[] {
  const seen = new Map<string, string>();
  for (const [id, name] of pairs) {
    if (id !== "") {
      seen.set(id, name === "" ? id : name);
    }
  }
  if (chosen !== undefined && !seen.has(chosen)) {
    seen.set(chosen, chosen);
  }
  return [...seen.entries()]
    .map(([id, name]) => ({ id, name }))
    .sort((a, b) => a.name.localeCompare(b.name, "en"));
}

function scoped(
  rows: readonly ScopedChoice[],
  chosenServer: string | undefined,
  chosen: string | undefined,
): readonly ScopedChoice[] {
  const seen = new Map<string, ScopedChoice>();
  for (const item of rows) {
    const key = scopedValue(item.serverId, item.id);
    if (item.id !== "" && !seen.has(key)) {
      seen.set(key, item);
    }
  }
  if (chosen !== undefined) {
    const known = rows.some(
      (item) =>
        item.id === chosen &&
        (chosenServer === undefined || item.serverId === chosenServer),
    );
    if (!known) {
      const serverId = chosenServer ?? "";
      seen.set(scopedValue(serverId, chosen), row(serverId, chosen, ""));
    }
  }
  return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name, "en"));
}

const SEPARATOR = "|";

export function scopedValue(serverId: string, id: string): string {
  return `${serverId}${SEPARATOR}${id}`;
}

// The value of the choice the filter names, or an empty string.
export function chosenValue(
  options: readonly ScopedChoice[],
  serverId: string | undefined,
  id: string | undefined,
): string {
  const found = options.find(
    (option) =>
      option.id === id &&
      (serverId === undefined || option.serverId === serverId),
  );
  return found === undefined ? "" : scopedValue(found.serverId, found.id);
}

export type ScopedSelection = Readonly<{
  server: string;
  person: string;
  library: string;
}>;

// A person and a library each bring their own server. The control that was
// just changed decides the server; whatever lives on another one is let go.
export function resolveScope(
  next: ScopedSelection,
  previous: ScopedSelection,
): Pick<ActivityFilter, "mediaServerId" | "mediaUserId" | "libraryId"> {
  // "All servers" lets go of the person and library it was scoped to, as
  // removing the server's chip does, unless one was picked in the same step.
  if (
    next.server === "" &&
    previous.server !== "" &&
    next.person === previous.person &&
    next.library === previous.library
  ) {
    return {};
  }
  const person = splitScoped(next.person);
  const library = splitScoped(next.library);
  const candidates = [
    { changed: next.server !== previous.server, serverId: next.server },
    { changed: next.person !== previous.person, serverId: person.serverId },
    { changed: next.library !== previous.library, serverId: library.serverId },
  ].filter((candidate) => candidate.serverId !== "");
  const serverId =
    candidates.find((candidate) => candidate.changed)?.serverId ??
    candidates[0]?.serverId ??
    "";
  const keeps = (choice: { serverId: string; id: string }): boolean =>
    choice.id !== "" && (choice.serverId === serverId || serverId === "");
  return {
    ...(serverId === "" ? {} : { mediaServerId: serverId }),
    ...(keeps(person) ? { mediaUserId: person.id } : {}),
    ...(keeps(library) ? { libraryId: library.id } : {}),
  };
}

function splitScoped(value: string): { serverId: string; id: string } {
  const at = value.indexOf(SEPARATOR);
  return at < 0
    ? { serverId: "", id: "" }
    : { serverId: value.slice(0, at), id: value.slice(at + 1) };
}
