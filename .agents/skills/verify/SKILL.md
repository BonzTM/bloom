---
name: verify
description: Prove a change to Bloom by starting the built binary with an empty database and using it as an operator or a member does, through the API and the browser. Use before a commit that changes behavior, when asked to verify Bloom, or to reproduce a bug from a user's side. Tests alone are not this proof.
---

# Verify Bloom

`make verify` proves the code. This skill proves the program: the one binary that an operator starts, with the embedded frontend, its database and its log.

## Safety rules

- Never point the driver or a manual run at a real Bloom database, a real media server, Sonarr, Radarr or a notification channel. A run can create users, send requests and send messages.
- Use a local stub for an external system. Say in the report which system was a stub. Bloom refuses loopback addresses, so bind the stub to a private address of this machine, such as the one of the Docker bridge, and not to all interfaces.
- Never print a real key or password. The driver uses fixed test values.

## 1. Run the driver

```bash
make web-ci web-build      # after a change in web/, or on a new checkout
EVIDENCE_DIR="$(mktemp -d)" make verify-runtime
```

It builds the binary, applies the migrations to an empty SQLite database, starts Bloom on a free loopback port and stops it at the end. The evidence stays. Each line is `PASS` or `FAIL`, the check, and its evidence file. Exit 1 means that a check failed. Exit 2 means that nothing was proven.

For a change to SQL or migrations, run `scripts/verify-runtime.sh --postgres` too. It uses its own disposable container. The driver ignores every `BLOOM_*` variable of your shell except `BLOOM_BIN`.

### Background work

For a change to a worker, to the wiring in `internal/runtime` or to the client of an outside service, run this too:

```bash
EVIDENCE_DIR="$(mktemp -d)" make verify-workers      # both databases, about 75 seconds
scripts/verify-workers.sh --sqlite                   # one database; no PostgreSQL container
```

It starts the binary against the stand-ins in `test/runtime/standin/`, sets everything up through the API, and prints `PASS` or `FAIL` for each worker and database. It covers watch tracking, library sync, imports, end dates, unfinished signups, sending requests, availability, and notifications. The evidence has each last answer of the API, the log, and each call that a stand-in got.

- It takes `BLOOM_BIN`, `EVIDENCE_DIR` and the exit codes of the first driver. It also needs Docker. Without a Docker bridge, set `STANDIN_ADDRESS` to a private address of this machine.
- For a binary older than 57ac91a, set `REPEAT_SYNC=yes`. Its library sync can fail on SQLite. Each repeat prints a `NOTE`.
- The access expirer and the search for new media servers run once a minute, so the run cannot be faster.
- The metadata service has no address setting. Bloom reaches its stand-in through `HTTPS_PROXY` and `SSL_CERT_FILE`, and that proxy refuses each other address.
- For a new worker, add a check to `workers` in `test/runtime/workers_test.go`. Then build a binary in which only this worker does not start, and see only this check fail.

### Upgrade

For a migration, or a change to what Bloom does when it starts, run this too:

```bash
EVIDENCE_DIR="$(mktemp -d)" make verify-upgrade      # both databases, about two minutes
```

An older version (`BASE_COMMIT`, or a binary in `BASE_BIN`) makes an installation through the API and its workers, with records in every table. The newer one migrates it and starts. The check compares every record of every older table, once after the migration and once after the start. `*-differences.txt` in the evidence lists each difference.

On the upgraded installation it then checks that each session and permission is as before, that every route of the older version answers an owner, a member and a visitor with the same class of status (`routes.tsv`), that a browser loads every page of the menu (`pages.tsv`), and that all workers go on, also with the signup and the end dates that the older version stored. It needs Chrome, or its path in `CHROME`.

- A difference on purpose needs an entry with its reason in `migrationChanges` or `workerChanges` in `test/runtime/upgrade_test.go`. Tie it to the rows that may change. Never exclude a whole table.
- A permission that a migration gives on purpose needs an entry in `addedPermissions` in `test/runtime/access_test.go`.
- A new table needs a record in `test/runtime/installation_test.go` when a later version becomes the older one. A table without a record proves nothing, and the check says so.

## 2. Drive the change itself

The drivers cover sign-in, accounts, permissions, sessions, shutdown, the log and the workers. They do not know your change. Start an instance that stays up, and find the row of your change:

```bash
scripts/verify-runtime.sh --keep   # prints the address, the login and a cookie file
```

| Feature | Where a user finds it | What proves it |
|---|---|---|
| accounts and roles | `/admin/accounts`, `/admin/roles` | the change is there after a reload, and an account without the permission gets 403 |
| invites | `/admin/invites`, then `/invite/<code>` in a signed-out browser | the new user exists on the media server stub, and a used or expired code is refused |
| media servers, libraries | `/admin/media-servers`, `/admin/libraries` | the items of the stub are listed, and an unreachable server shows an error and not an empty list |
| playback and statistics | `/admin/playback`, `/admin/statistics`, `/statistics` | the numbers match the sessions that the stub reported, also after a restart |
| discovery and requests | `/`, `/search`, `/my-requests`, `/admin/requests` | the request reaches the download stub once, also when it is sent twice. Count added titles and search commands separately: Bloom repeats a search after a failure |
| notifications | `/admin/notifications`, `/notifications` | the stub received one message with the expected text |
| imports | `/admin/imports` | the counts match the file, and a second import adds nothing |

- For a screen, use the browser. Look at it at a phone width and a desktop width. Keep a screenshot before and after the action.
- For a write, read the result back through a second path: a reload, another account or the database.
- Drive one wrong input and one account without the permission.
- A page that needs data that you cannot create is not verified. Say so. Do not weaken the check.

## 3. Compare with the base

For a bug fix, show the failure first. Build the base commit in a second worktree and run the same steps with `BLOOM_BIN=<that binary>`. A check that passes on both sides proves nothing about the fix.

When you add a check to the driver, break the code in a scratch copy and confirm that the check fails.

## Report

Give a table with the claim, the steps, the result on the base, the result on the change and the evidence file. Then list what you did not verify and why. Never leave that list out. Write "none" if it is empty.
