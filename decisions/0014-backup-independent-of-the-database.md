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
   Everything else comes from an answer, a request, or a line of a file with at most that size.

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
- **Bad:** two installations with the same secret key have the same installation ID. Whoever deletes
  old backups must also know which ones it wrote itself.
- **Review when:** a backup takes too long for its interval, or a table needs generated values.

A change of the layout gets a new format number, and a restore must still read the older ones.
Rollback is an older image. The command stores nothing.

## Proof

`scripts/verify-workers.sh --backup` compares every record of a backup of 1 GB with the database, in
both databases and during writes, with a reader of its own. It also measures the memory.

## Alternatives

- **The tools of each database**, such as `pg_dump` and `VACUUM INTO`. Rejected: the file fits one
  database, the tools are not in the image, and `VACUUM INTO` needs the space a second time.
- **A SQLite file for both.** Rejected: it must be built on disk before it can be sent.
- **SQL statements.** Rejected: a restore would run what is in the file, and the two databases write
  values differently.
- **The API as the source.** Rejected: it leaves out password hashes, sessions, and credentials on
  purpose, and it cannot read one moment.
