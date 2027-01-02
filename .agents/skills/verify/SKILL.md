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
EVIDENCE_DIR="$(mktemp -d)" make verify-workers      # both databases, about 3 minutes
scripts/verify-workers.sh --sqlite                   # one database; no PostgreSQL container
scripts/verify-workers.sh --access                   # only who can do what, about a minute
scripts/verify-workers.sh --calendar                 # only the calendar with 1,001 titles, about 6 minutes
scripts/verify-workers.sh --outage                   # only the outage below, for the full 2 minutes of AC-3
scripts/verify-workers.sh --alerts                   # only the alerts for indexers in real time, about 55 minutes
```

It starts the binary against the stand-ins in `test/runtime/standin/`, sets everything up through the API, and prints `PASS` or `FAIL` for each worker and database. It covers watch tracking, library sync, imports, end dates, unfinished signups, sending requests, availability, notifications, alerts, and the release calendar. For an alert, it moves the time that Bloom counted. `TestOP6Alerts` in `internal/runtime` proves the 10 and 15 minutes. `--alerts` moves no time: after 5 searches, it waits 30 minutes for the alert and 15 for its end. CI does not run it. Run it after a change to `internal/alert`, or to when Bloom calls a failing indexer. The calendar has its own installation, because its checks restart Bloom and move the stored times by a day. It also keeps every place for calls to the media server in use, and asks each route for a media server that does not exist (`unknown-server.tsv`). The evidence has each last answer of the API, the log, and each call that a stand-in got.

At the same time, one of two Radarr stand-ins stops, once by refusing connections and once by never answering, and then works again. The run shows that only its connection fails and since when, that the other one still takes requests, and that the failure clears in the same running Bloom. One of the outages also has a restart. From the stop until the recovery, it reads `/readyz`, every address of the web app and every GET route.

It also restarts Bloom while a slow channel takes a message, and while the database is busy with
the answer of a channel. Each message must arrive once.

It also signs people up at a media server that is slow, refuses, or answers after Bloom gave up, and kills Bloom during three signups. Meanwhile everybody else must still be able to sign in, and no invite may make more people than it allows. A killed signup is settled after two minutes, and the run waits for the clock. `--upgrade` leaves such signups to the older version.

The short outage ends when its checks are done, after about a minute. It proves each result, but not that they hold for 2 minutes. Run `--outage` after a change to `internal/connection`, `internal/fulfilment` or the client of a download manager. A new GET route needs a path or a reason in `test/runtime/pages/pages.go`, and `make verify` says so.

In a third installation, a visitor, an account without permissions, a member, an approver, an owner, and an owner without `stats.read.all` call every route that the running version mounts, with a valid body. A route for a person's record is called for an own and for a foreign one. Each call starts from the same records: the check undoes every change of the call before. It compares the decision, the records, fields and list lengths of the answer, the rows of an export, every stored value, the calls to other services and the mails, and the security log with `test/runtime/access/matrix.txt`. The rules of a route in that file come from a person, and a test derives each decision from them.

- For a new route, write its rules first. Never take them from a run. Then, and for a wanted difference, run `--access`. Read each changed line of `sqlite-access/matrix.txt` in the evidence, and copy it. A route that changes something also needs a valid call in `test/runtime/access/calls.go`. The call must reach its success for the owner. Otherwise a `409` or `422` hides who may do it.
- A rule that compares what two people hold needs a second try. Calls on an account run against somebody with every permission by themselves. A call that gives something gets a `Stronger` variant in `calls.go`.
- When the run says that it cannot tell which record changed, give those records names in `matrix_people_test.go`. Make two records of a kind when a call changes one of several.
- Another way of signing in needs one entry in `ways` in `test/runtime/matrix_people_test.go`. Every answer, stored value and log entry is then compared with the one of a session. A difference on purpose needs its exact text and its reason in `permitted` in `test/runtime/access/matrix.go`.
- A call with an API key must not change how or whether somebody signs in (ADR 0017). The check looks at what the call changed, not at the route. A new table or column that a key may change needs an entry in `keyMayChange` in `test/runtime/access/sign_in.go`, after somebody decided that.
- To prove the check itself, remove a permission check in a scratch copy and run it with that binary. Removing them all must name every route that has one.

- It takes `BLOOM_BIN`, `EVIDENCE_DIR` and the exit codes of the first driver. It also needs Docker, and Chrome or its path in `CHROME` for the calendar page. Without a Docker bridge, set `STANDIN_ADDRESS` to a private address of this machine.
- For a binary older than 57ac91a, set `REPEAT_SYNC=yes`. Its library sync can fail on SQLite. Each repeat prints a `NOTE`.
- The access expirer and the search for new media servers run once a minute, so the run cannot be faster.
- The metadata service has no address setting. Bloom reaches its stand-in through `HTTPS_PROXY` and `SSL_CERT_FILE`, and that proxy refuses each other address.
- For a new worker, add a check to `workers` in `test/runtime/workers_test.go`. Then build a binary in which only this worker does not start, and see only this check fail.

### Backup and restore

For a new table, or a change to `internal/backup`, `internal/db/backup*.go` or `internal/db/restore*.go`, run this too:

```bash
EVIDENCE_DIR="$(mktemp -d)" make verify-backup      # both databases, about 4 minutes
scripts/verify-workers.sh --backup --large          # with 1 GB, as OP-11 asks; for a change to how records are read or written
scripts/verify-workers.sh --restore                 # only the restore
```

It fills every table, backs up while others write, and compares every record with the database through a reader that shares no code with Bloom. `backup-measurements.txt` has the time, the memory and the slowest write. A new table needs a record in `laterRecords` in `test/runtime/backup_test.go`.

The restore fills each database from a backup of each, also in a version with one more migration, and compares every record. It checks each refusal with its exit code, and kills the restore while it loads, upgrades and finishes, and starts a second one beside it. Then it goes on with the old installation, stops it, and starts two processes on the restored one: what was removed works again, and nothing is sent twice. For a new kind of thing that a backup brings back, such as an API key, add one function to `restoredParts` in `test/runtime/restored_parts_test.go`.

### Upgrade

For a migration, or a change to what Bloom does when it starts, run this too:

```bash
EVIDENCE_DIR="$(mktemp -d)" make verify-upgrade      # both databases, about a minute and a half
```

For a change to a migration, CI runs it a second time from the version directly before, in the same job `upgrade`. Run `make verify-upgrade-before` here only to repair a red one, and for a change that stores something without a migration, `BASE_COMMIT="$(git merge-base HEAD origin/main)" make verify-upgrade`.

An older version (`BASE_COMMIT`, or a binary in `BASE_BIN`) makes an installation through the API and its workers, with records in every table and a message that waits for its channel. The newer one migrates it and starts. The check compares every record of every older table, once after the migration and once after the start. `*-differences.txt` in the evidence lists each difference.

On the upgraded installation it then checks:

- the exact roles and permissions of every account, in the session from before and after a new sign-in, also with single sign-on
- the exact status of every route of the older version, for an owner, a member, a visitor, and one person for each permission (`routes.tsv`), and every field that an owner got. Each route that reads must answer somebody. The people with one permission ask on PostgreSQL only, when both databases run
- every page of the older router in a browser, line by line against the older version with its own frontend (`pages.txt`). A page that the older version cannot show is an error, because it proves nothing. The browser reaches nothing but Bloom, so each studio and network shows its name in place of its logo. It needs Chrome, or its path in `CHROME`
- every worker, also with the signup, the upload and the end dates that the older version stored

A second installation goes back one version at the same time, as `docs/upgrading.md` describes. The newer version leaves requests that wait, that were approved and not sent, that a manager accepted before Bloom was killed, and that are finished. Then the older version starts on the same database. Additions, changes of a known title and search commands are counted separately for each title, and the seasons and tags must be the requested ones.

- A dispatch lease lasts ten minutes. The normal run moves its stored end while Bloom is stopped, so it proves what happens after the end. `scripts/verify-workers.sh --upgrade --real-lease` waits for the clock, takes about 12 minutes, and also proves that nothing is sent again before the end. Run it for a change to how requests are sent.
- A difference on purpose needs an entry with its reason in `test/runtime/changes_test.go`. Tie it to the rows that may change. Never exclude a whole table. `Times` sets how often it must happen.
- A migration that gives old records more than an empty value in a new column needs an exception with its reason in `switchedOn`, in the same file.
- A page that loses a line on purpose needs an entry in `changedLines` in `test/runtime/pages_test.go`.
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
| notifications | `/admin/notifications`, `/notifications` | the stub received one message with the expected text, and each person who wants a request event got their own email |
| alerts | `/admin/alerts`, and **Alerts** in the channel form | the channel stub received one message when the service failed for long and one when it worked again, and the page shows it in between |
| followed titles | `/followed-titles`, and **Notify me** on a title page | a movie and a series with one number are separate entries, and only the kept one is in the recipients of the stub's message |
| own contact | `/notifications`, then the link `/confirm-email/<code>` of the message | the address is confirmed after the link, and the code of another account gets 404 |
| problem reports | the page of a title, `/problem-reports` | the channel stub received the title and a link without text or name, and another member gets 404 |
| release calendar | `/calendar` | a date of the stub is on its day for the person who follows or requested the title, and not for another member. Bloom reads a title again after a day: `test/runtime/calendar_test.go` shows how to move that time |
| modules and indexers | `/admin/modules`, then `/admin/indexers` | the menu has the page only while the module is on. A right key, a wrong key, a web page and the other kind give four different answers. The stand-in is `test/runtime/standin/indexer.go` |
| download clients | `/admin/download-clients`, with Indexers and Downloaders on | **Show categories** and **Check and save** with right and wrong data for each kind, and **Login refused** after the password changed at qBittorrent. The stand-in is `test/runtime/standin/download_clients.go` |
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
