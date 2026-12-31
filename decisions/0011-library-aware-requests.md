# 0011. Derive title availability from the library catalog

- **Status:** Accepted
- **Date:** 2026-12-30

## Context

[ADR 0008](0008-requests-and-metadata.md) marks a request available, but a
title's badge showed only the caller's own latest request. Titles already in
the library looked requestable. A series request also completed when its first
episode arrived. The library catalog ([ADR 0010](0010-history-import-and-statistics-parity.md))
now stores TMDB identifiers, so it can answer both questions.

## Decision

1. **The catalog is the source of availability.** Availability is computed on
   read from active catalog items and open requests, never stored. A removed
   item stops counting at the next sync. A title a request delivered counts as
   held until every server has completed a walk that began after delivery,
   because the catalog cannot have seen it before.
2. **Episodes are counted from their own narrow table.** One row per episode
   file holds its season and number range. A page of titles is answered by one
   query over two covering indexes. Placeholder episodes have no row.
3. **TMDB says what has aired.** A season is complete when every aired episode
   is present. Sonarr's own count is the fallback where the two number a season
   differently, so a request cannot wait forever for episodes that do not exist.
4. **The profile decides whether a copy counts.** The catalog does not know
   quality. A profile with `separate_copy` ignores copies it did not deliver;
   every other profile accepts any copy.
5. **A cancelled request is stored as declined with a cancellation time.** The
   status constraint stays as it is, and an older binary reads the row as
   closed and outside the quota.
6. **An open request blocks its own profile only.** Title answers name the
   profiles that would be refused, computed by the rule the server applies, so
   the form and the server cannot disagree.
7. **An approver can close a request that will not arrive.** Closing is a
   guarded update that also clears the dispatch lease. The dispatch and
   availability workers use the same status guard, so exactly one of them ends
   the request. It is stored as declined and leaves the download manager alone.

## Consequences

- The rules run inside the transaction that creates the request, so two people
  cannot slip past them together.
- A library an operator excluded is not in the catalog, so its titles look
  absent once the next sync completes.
- A list page asks TMDB for the seasons of held series it has not seen in six
  hours, within a fixed time budget. A series it could not read shows as
  partial until the next view.

## Alternatives Considered

- **Compare quality from stream details.** Rejected: the catalog has no stream
  data, and a resolution does not name a profile's target.
- **Treat every profile with another quality profile as separate.** Rejected:
  an installation with two ordinary profiles would never refuse a request.
- **Store availability on requests.** Rejected: it goes stale when files leave.
