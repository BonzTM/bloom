# 0001. A neutral name for statistics-backup imports

- Status: shipped
- Owner: BonzTM
- Criteria approved by, on: the owner asked for the change on 2026-12-31. The criteria below are assumptions until the merge.

## Problem

The Imports page, the API and the code name another project. The owner wants Bloom to
describe what it can do and to name no project that inspired it.

## Outcome

An operator who imports a backup reads what kind of file Bloom takes. History that was
imported before stays as it is.

## Acceptance Criteria

| ID | Given | When | Then | Proof |
|---|---|---|---|---|
| AC-1 | an administrator on the Imports page | they choose a source | the choice reads "A statistics backup file for that server", and the hint describes the file | frontend test |
| AC-2 | a valid backup file | it is sent with `source=statistics_backup` | `201`, and the job shows `statistics_backup` | API test, running program |
| AC-3 | the same file | it is sent with the earlier source value | `422`, not `201` or `500` | API test, running program |
| AC-4 | watches and jobs that an earlier version stored | the API lists, filters or exports them | each shows `statistics_backup`, and the filter finds them | database suite on both engines |
| AC-5 | a new import | it is stored | the database row holds the value that the earlier version reads | database suite on both engines |
| AC-6 | an export from an earlier version with such watches | it is imported | the watches are imported, not skipped | importer test |

## Non-Goals

- A new stored value. That needs a migration one release later, after no older binary runs.
- An alias for the earlier value in API requests.

## Must Not Change

- The file format, deduplication, deleted history, and the schema.
- The license credit in the list of studios and networks.

## Assumptions And Open Questions

| Question | Default that applies without an answer |
|---|---|
| May the API value change without a transition? | Yes. Bloom has no release yet, and its own web page is the known client. |
| May an older Bloom read a new export? | It skips the watches of this source. The changelog says so. |

## Slices

1. All criteria in one change, because the page and the API ship in one binary.
