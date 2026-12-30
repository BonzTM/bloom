import { ApiError } from "../../../lib/api/errors.js";
import { endOfLocalDay, localDay } from "../../../lib/day.js";
import { formatDate, formatExact } from "../../../lib/when.js";
import type {
  LibraryAccess,
  Person,
  PersonExpiry,
} from "../api/people-schemas.js";

export function libraryAccessLabel(access: LibraryAccess): string {
  if (access.all) {
    return "All libraries";
  }
  const count = access.library_ids.length;
  if (count === 0) {
    return "No libraries";
  }
  return count === 1 ? "1 library" : `${String(count)} libraries`;
}

// "Jan 31, 2027", with what happened once the day has passed.
export function expiryLabel(expiry: PersonExpiry | undefined): string {
  if (expiry === undefined) {
    return "Never";
  }
  const day = endLabel(expiry.expires_at);
  switch (expiry.state) {
    case "applied":
      return `Ended ${day}`;
    case "skipped":
      return `${day}, not applied`;
    case "scheduled":
      return expiry.last_error === undefined ? day : `${day}, retrying`;
  }
}

// What the person can really open: a block list overrides the allowed ones.
export function personLibrariesLabel(person: Person): string {
  const blocked = person.blocked_library_ids?.length ?? 0;
  return blocked === 0
    ? libraryAccessLabel(person.library_access)
    : `All except ${String(blocked)}`;
}

// "Jan 31, 2027", or with the time when access ends before that day does.
export function endLabel(expiresAt: string): string {
  const end = new Date(expiresAt);
  const day = localDay(end);
  return end.getTime() === endOfLocalDay(day)?.getTime()
    ? formatDate(end)
    : formatExact(end);
}

// Why one server's people are missing, in a sentence that names the server.
export function describeServerFailure(server: string, error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 409) {
      return `${server} does not support managing users.`;
    }
    if (error.status === 503) {
      return `${server} is busy right now, so its people are not shown.`;
    }
    if (error.reason === "unauthorized") {
      return `${server} refused Bloom's API key, so its people are not shown.`;
    }
    if (error.status === 502) {
      return `${server} did not answer, so its people are not shown.`;
    }
  }
  return `The people on ${server} could not be loaded.`;
}
