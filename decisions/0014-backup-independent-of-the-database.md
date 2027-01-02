# 0014. A backup that does not depend on the database

- **Status:** Accepted
- **Date:** 2027-01-01
- **Owner:** BonzTM

## Context

Bloom runs on SQLite or PostgreSQL ([ADR 0004](0004-sqlite-default-postgres-parity.md)). Each has
its own tools for copies. Their files do not fit the other database, and nothing shows that a copy
works. [Spec 0006](../specs/0006-trail-alerts-keys-and-backup.md) asks for one backup that is exact,
fits both, and can be restored by a later version.

The container can write only to `/tmp`, which can be memory. A backup of 1 GB must need at most
128 MiB more memory. People use Bloom meanwhile.

## Decision

**The file.** `bloom backup` writes one zip to standard output:

| Entry, in this order | Contents |
|---|---|
| `backup.json` | version of the format, time, version of Bloom, ID of the installation, ID of the secret key, version of the schema, and each table with its columns |
| `records/<table>.jsonl` | one JSON array for each record, in the order of the columns |
| `checksums.json` | for each entry before it: the number of records and the SHA-256 |

1. **It is written and read from start to end.** Nothing needs a temporary file. A restore can refuse
   a wrong key or a later version after the first entry. A file without the last entry is not complete.
   The comment of the zip is the SHA-256 of every byte before it, so each changed byte shows.
2. **Both databases give the same values.** A truth value is 0 or 1. A time is a text in UTC with
   microseconds. Bytes are base64. Text that is not valid UTF-8, which only SQLite can hold, is
   `{"bytes": "<base64>"}`. So no value changes on the way. PostgreSQL cannot hold such a text, or
   one with a zero byte. The backup keeps it exactly. A restore into PostgreSQL then refuses the file
   and names the record. It never changes the text. A restore into SQLite takes it.
3. **A table comes after the tables that it refers to.** A restore can add the records in this order
   and keep the foreign keys on. Two tables that refer to each other fail the backup.
4. **Every table is in it, from the catalog of the database.** One list in the code names the tables
   that Bloom can restore. A table that is not in it fails the tests and the command, until somebody
   decides. After one step back, the tables of the newer version are in the backup too.
5. **The database makes up no values.** A column with generated values fails the backup, because its
   generator would have to be restored too. Bloom makes its IDs itself.
6. **The history of the migrations is not in it.** A restore builds the schema of that version with
   the migrations, removes what they added, adds the records, and then upgrades. So a migration that
   was released must never change or go away.
7. **All records are from one moment.** One transaction reads them and never writes. In PostgreSQL it
   also holds the lightest table lock, so that no migration rewrites a table that is not read yet.
8. **The IDs do not reveal the key.** The ID of the key is the one in every stored credential. The ID
   of the installation is the one that Jellyfin sees. Both come from `BLOOM_SECRET_KEY` by HKDF.
   A key that opens none of the stored credentials is refused. When only some belong to another key,
   the backup has them as they are, and the command warns.
9. **Memory is bounded by the largest value, not by the database.** One record at a time is in memory.
   The largest value is a part of an upload with 1 MiB, and both databases refuse a longer one.
   Everything else comes from an answer, a request, or a line of a file with at most that size. JSON
   can make a text six times as long. So one record has at most 16 MiB in the file. The backup refuses
   a longer one, and the restore stops in it before it has all of it.

**The restore.** `bloom restore` reads the file from standard input and makes a new database.

10. **It checks first, then asks, then builds.** A wrong key and a later version show in the first
    entry. A database that exists is refused without opening it for writing.
11. **It builds beside the destination, and publishes once.** In a private place it makes the schema of
    the backup, adds every record, compares the checksums and the counts, and upgrades to this
    version. One step then gives all of it the final name, and that step fails when there is a
    database by now. Until then, and after every error or kill, the destination is as it was.
    - SQLite: a file with its own name in the same folder. It is closed and written to the disk, and a
      hard link gives it the name of the database. A hard link never replaces a file.
    - PostgreSQL: a schema with its own name in the same database. One transaction moves every table
      and view into the schema of Bloom. The table with the version of the schema goes first, because
      every Bloom makes it first. So its unique name decides between two that come at the same time.
    A private place has a lock as long as its restore runs. The next restore removes the ones without.
    No other command of Bloom has to know about restores.
    The file comes from a pipe, so its checksum is known only at the end. When the database refuses a
    record, the restore reads the rest first. Then it says whether the file was changed, or whether the
    fault is one of the database.
12. **One record is added:** when the restore happened, and from which backup. It tells later work
    what waited in the backup and can have happened since.

**The daily backup.** It writes into a directory that the operator chose.

13. **One process at a time, by a lease in the database.** It lasts an hour, and a run has at most 50
    minutes, so nothing renews it. Each step of a run needs the lease.
14. **The list says first what happens next to a file.** A short transaction sets `writing`,
    `publishing`, `complete`, or `deleting`. The work in the directory comes after it, and never inside
    a transaction: a volume can stop answering, and SQLite has one writer. The next run finishes what a
    kill left. It first removes the unfinished file. After that, no late run can give it its name.
15. **Nothing can cancel a call that hangs in the operating system.** So Bloom gives a run up after its
    limit, and begins no other one in this process until the call returns. A stop does not wait.
    - Bloom reads each file back completely before it gets its name.
    - Bloom writes the backup that is due first, and only then removes old files. One that cannot be
      removed stays on the list and is counted. It never stops a backup, and never makes a good one a
      failure. A run tries at most 50, and the next one goes on from there.
    - The order of writing decides which files stay. The clock can go back.
    - When the file that was written last is missing, the directory may be another one, and Bloom
      writes nothing until the operator confirms it. That counts for the next run only. For this, and before it deletes a file, it compares
      the size and the checksum at the end. It does not read old files again.
16. **A restore begins a new series.** The restored database has the list of the original. A copy for a
    test, with the same directory, would delete the backups of the original. Each restore adds one
    record, so another number of them shows that the list is not only ours. The first run then takes a
    new ID and an empty list. Nobody deletes the files from before a restore.

## Consequences

- **Good:** one file moves an installation between the databases, and a person can read it with
  ordinary tools.
- **Good:** nobody waits for a backup.
- **Bad:** anyone who has the file can read names, email addresses, watch history, password hashes,
  and sign-in sessions. The owner accepted this in spec 0006. Only stored credentials are encrypted.
- **Bad:** the checksums find damage. They do not show who wrote the file.
- **Bad:** in PostgreSQL, a migration waits for a running backup. In SQLite, the write-ahead log grows
  until the backup ends. Without that log, which the default setting turns on, writes wait too, and the
  command says so.
- **Bad:** a restore needs a new database. In PostgreSQL, the user must be allowed to create a schema.
  In SQLite, the file system must have hard links.
- **Bad:** two installations with the same secret key have the same installation ID. So the daily
  backup has its own random ID.
- **Review when:** a backup takes too long for its interval, or a table needs generated values.

A change of the layout gets a new format number, and a restore must still read the older ones.
Rollback is an older image. It ignores the table with the times of the restores.

## Proof

`make verify-backup` restores a backup of each database into each, in this version and a later one,
and compares every record. It refuses each bad file, and kills the restore in each step. During
writes, it compares every record of a backup of 1 GB with the database, and measures the memory. Its
reader shares no code with Bloom.

## Alternatives

- **Restore into the database itself**, with a mark that keeps Bloom away. Rejected after two tries:
  each clean-up after an error could delete what another Bloom or another restore had made since.
- **The tools of each database**, such as `pg_dump` and `VACUUM INTO`. Rejected: the file fits one
  database, the tools are not in the image, and `VACUUM INTO` needs the space a second time.
- **A SQLite file for both.** Rejected: it must be built on disk before it can be sent.
- **SQL statements.** Rejected: a restore would run what is in the file, and the two databases write
  values differently.
- **The API as the source.** Rejected: it leaves out password hashes, sessions, and credentials on
  purpose, and it cannot read one moment.
