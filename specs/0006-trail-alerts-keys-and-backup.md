# 0006. Title trail, calendar, alerts, API keys, and backup

- Status: shipped
- Owner: BonzTM
- Criteria approved by, on: BonzTM, 2027-01-01

Part of slice 3 in [spec 0002](0002-modules-and-engines.md). These five areas belong to the platform
and are always on. Each can be built and released without the others.

## Problem

- When a title does not arrive, the operator reads the logs of several apps.
- A broken connection stays unnoticed. One lasted 8 days in October 2026 (spec 0002).
- Nobody can see when a title comes out, which people often ask for (`docs/requirements.md`).
- A script must sign in with a password.
- Bloom makes no backup, and nothing shows that a copy of its database works.

## Outcome

One page says where a title is stuck. One message says when something breaks, and one when it works
again. People see what comes out when. Scripts use a key that can be revoked. A backup is written every
day to a place that the operator chose, and a tested command brings back exactly what was in it.

## Terms And Numbers

| Term | Meaning |
|---|---|
| **Trail** | the steps of one title, kept as long as the request or download, and not only for 30 days like the message log |
| **Alert** | one open cause. Each channel gets one recorded message when it opens, and one when it ends, after 15 minutes without the cause. One can arrive twice only if the service gave no clear answer (ADR 0009) |
| **Key** | 256 random bits behind a fixed prefix, stored as a hash. It ends after 1 year, or 30 or 90 days, or never |
| **Backup** | one `.zip` with every record, the version of the schema, counts, checksums, and the IDs of the installation and of its secret key. It fits both kinds of database |

| Alert | Opens when |
|---|---|
| No indexer answers | for 30 minutes no site that is on gave a good answer, and the newest call to each failed. It must have failed twice, unless a wait forbids the second call. Limits of the operator and time in which Bloom was stopped do not count |
| One indexer fails | that lasts 24 hours for one site |
| A service fails | a media server, download manager, or download client has failed for 10 minutes |
| Sends are stuck | a client that answers refused 3 in a row, or one is uncertain for 10 minutes |
| Backup fails | a scheduled one failed, or the newest good one is older than 2 intervals |

The wider cause hides the narrower one. Turning a module off ends its alerts without a message.

## Acceptance Criteria

Proofs use the built binary with test services on both databases, unless they say otherwise.

| ID | Given and when | Then | Proof |
|---|---|---|---|
| OP-1 | approved requests did not arrive: the download manager is away, refused the title, or took it and has no download. A release failed at a download client. An unrelated connection fails too. The operator opens each title, also after 31 days | one page lists each step with its time, and names the step and the connection that failed, never the unrelated one. An older request says "not recorded" where Bloom has no time | browser, moved clock |
| OP-2 | a member with a request, another member, and an approver open its trail | the first sees steps and times, without names of connections, releases, folders, or people. The second gets `404`. The approver sees the connection. Releases and folders also need `downloads.manage` | API test |
| OP-3 | the calendar has a movie with 3 kinds of dates and a series with 3 coming episodes. One date moves, one title cannot be read, and later TMDB is away. In another run, 1,001 titles qualify | each date is on its day, with its kind. The moved one is right within 24 hours. The broken title is skipped and counted. Without TMDB, the last dates stay, with their age. Of 1,001 titles, 1,000 are read, and the page says that 1 is left out | moved clock |
| OP-4 | there is a library title, one that A follows, and one that B requested. A, B, an approver, and an account that may not browse look | the first three see the library title. Only A sees the second. B and the approver see the third. The last account gets `403` | API test |
| OP-5 | 3 sites fail, after 5 searches. One channel has health alerts, and one does not. In a second run, each site first answers `503` with a `Retry-After` of 24 hours | no message in the first 10 minutes. By minute 35, 1 message in the first channel and 0 in the other. One more comes 15 minutes after the next good call that the waits allow, or after **Test** | real time: `scripts/verify-workers.sh --alerts`. Controls with 0 messages: one site works, no site exists, the module is off |
| OP-6 | each other cause begins, flaps 10 times in an hour, and ends. Bloom restarts, two processes run, and the clock moves 2 hours both ways | 1 message and 1 end for each. A second copy after an unclear answer has the same delivery ID. No message has an address, a credential, or a person's name. Open alerts are on a page for `admin.settings` | moved clock |
| OP-7 | an account without permissions, a member, an approver, and an owner each have a session and a key. Each calls **every** mounted route with both, for own and foreign records, with a valid body and from equal starting records | the same decision, visible records, protected fields, and changes, except for OP-9. New IDs, codes, and times are compared by their meaning. A key has no current browser session. Public sign-in, callback, and sign-out routes follow their own session rules. A route of a module that is off gives `404` with `module_disabled`. A revoked key gets `401`, also with a valid session | a matrix from the routes of the running version, 186 today. It lists each permitted difference. A missing route or another difference fails it. Control: it fails when keys skip one permission check |
| OP-8 | a key works, and its owner reloads the page. Then it ends, or the account is disabled, deleted, or loses a role, or its media user is disabled where that is the only sign-in | the key was shown once, and is in no later answer, log, or column. The next call gets `401`, or `403` for the lost role. For the media user it takes up to 5 minutes, as for a session | API test, database search |
| OP-9 | the key of an owner creates a key, changes its own password, ends sessions, links or unlinks a media user for anyone, or changes how people sign in | `403` with `session_required`, and nothing changes | Control: a session can |
| OP-10 | one key makes 700 calls in a minute, and one address tries 20 wrong keys | the first gets `429` with `Retry-After` after 600. The address is slowed like wrong passwords. Another key notices nothing. Two different keys in one call get `401`. The security log has each creation, end, and refusal, never the key | API test, log search |
| OP-11 | a backup is made from 1 GB with a record in every table, while writes go on. Only `/tmp` can be written, and no backup directory is set | it has every record of one moment. Nothing stays in `/tmp`, and Bloom needs at most 128 MiB more memory. Stored credentials are still encrypted, and `BLOOM_SECRET_KEY` is not in it | record comparison, memory, search for test secrets |
| OP-12 | a daily backup keeps 14, with two processes. The directory has files of others: one with a name like ours, and a link. 18 days pass. On one the directory is full, and on one Bloom is killed while it writes | 16 backups became visible, each complete and read back. Exactly 2 were deleted, the oldest. The newest good one and the files of others stay. The unfinished file is never listed, and is gone after the next run | moved clock, files and checksums |
| OP-13 | no directory is set. Then one is missing, one cannot be written, and one is unmounted later | Bloom starts each time. The page says that the schedule is off, or why it fails. It writes nowhere else | Control: a good directory |
| OP-14 | a backup of each kind of database goes into an empty database of each kind, in this version and a later one | **every** record equals the original: accounts, passwords, roles, sessions, keys, invites, codes, credentials, and pending work, with their times. A credential, key, invite, and account that were removed after the backup work again. What had ended by then is still ended. New records can be added | `make verify-backup` in CI, with its own reader. Control: one changed record is found |
| OP-15 | the restore is killed while it loads, upgrades, and finishes. Or: a wrong secret key, also without stored credentials, a database that is not empty, a cut or changed file, or a backup of a later version | the installation from before is untouched and still starts. Bloom does not start on the unfinished one, and the restore can begin again. Each refusal has its own message and a failure code, and changes nothing | `make verify-backup` |
| OP-16 | the backup has pending work, some of which was done after it: a request, a download, an end date, a signup, and a message. Two processes start | a title or user that is already there is not added again. A missing title is added once. A download is not sent again. Each is handled as [below](#pending-work-after-a-restore) | additions at each test service: 0 for what is there, 1 for the missing title, 0 for the download |
| OP-17 | a member, and an account with only `admin.settings`, download a backup or read the keys of another person | `403`, and the security log has it | Control: an owner can |
| OP-18 | there are keys, a trail, an alert that waits, and a schedule. Bloom goes back and is upgraded again | [one step back](0004-module-switches-and-indexers.md#rules-for-every-pull-request) holds, for each of them by itself: a version without keys accepts none, one without alerts sends none, and one without the schedule makes no backup | `make verify-upgrade` |

## API Keys

A key has all permissions of its account (ADR 0006). It goes into `X-Api-Key` or
`Authorization: Bearer`, never into the address, and then the session cookie does not count. There is no
compatible API before slice 5, whose spec must run the matrix of OP-7 on it.

## Calendar

Once a day Bloom reads the dates of TMDB for `BLOOM_METADATA_REGION`: titles that people requested or
follow, and library series that have not ended. At most 1,000 titles, and 4 a second: first
requested ones, then followed ones, then library series, and in each the newest first. The page says how
many are left out. A date has no time, so it is the same in every time zone.

## Backup And Restore

- **Where.** `BLOOM_BACKUP_DIR` names a directory: a mounted volume, or a folder of the host. Without it
  the schedule is off. All processes need the same one. A download needs none.
- **How.** One process at a time writes a temporary file there, reads it back, and then names it. Bloom
  deletes only files that it recorded and that carry its installation ID. If its last one is not there,
  the volume may be gone, so it writes nothing and says so, until the operator confirms the directory.
- **Secret.** The file has names, email addresses, watch history, and password hashes. Only stored
  credentials are encrypted. The page says so.
- **Restore is exact.** Nothing is left out, switched off, or made invalid. The command reads the backup
  from standard input and fills an empty database, so the one from before stays as it is. First it shows
  the date of the backup, says that everything removed since then comes back, and asks.
- **Versions.** A newer Bloom restores an older backup and then upgrades it.

### Pending Work After A Restore

The records stay exact, and restored work goes on by its usual rules. Downloads are the one exception. The
restore adds one record of its own, when it happened, so that Bloom knows which downloads were waiting in
the backup.

| Work | What happens |
|---|---|
| approved request | Bloom looks for the title at Radarr or Sonarr first. There: recorded as sent. Not there: sent once. A search can run twice, as today |
| download that was waiting | Bloom looks for its mark at the client first. There: it follows that job. Not there: uncertain, and a person decides ([DL-6](0005-downloaders.md#acceptance-criteria)) |
| end date | applied as it stands in the backup, also when it was changed later |
| unfinished signup | Bloom looks for the user first |
| message | can arrive twice (ADR 0009) |

## Permissions

| Action | Permission |
|---|---|
| trail with connections | `requests.approve` |
| trail of an own request | `requests.read.own` |
| calendar | `requests.create` or `requests.read.own` |
| alerts | `admin.settings` |
| own keys | `api_keys.manage.own`, new |
| see and revoke the keys of others | `users.manage`, never for a person with more permissions |
| backup | `admin.backup`, new |

## Non-Goals

- Keys with fewer permissions than their account.
- New kinds of channels, and alert rules that an operator writes.
- A calendar file for other apps, and dates for music or books.
- Backup to another service, and restoring single records.

## Must Not Change

- Sign-in, sessions, and the protection against requests from other websites.
- Personal notification choices, and the export of watch history.
- `/readyz` covers only the program and its database.

## Proposed Decision (ADR)

**A backup that does not depend on the database.** It has records and the version of the schema. Later
migrations must keep old backups readable.

## Decided By The Owner, 2027-01-01

| Question | Decision |
|---|---|
| May a key do everything that its account can? | Everything except OP-9. This is an exception to AC-10 |
| Is a readable backup file acceptable? | Yes. With full encryption, a lost key would also lose the watch history |

## Pull Requests

[The rules for pull requests](0004-module-switches-and-indexers.md#rules-for-every-pull-request) apply.
Each one that stores something extends OP-18. The lanes do not need each other, except where noted.

- **Keys:** K1. The matrix of OP-7, with sessions only. K2. Keys: OP-7 to OP-10, and OP-17 for keys.
- **Backup:** B1. The backup command: OP-11. B2. The restore command: OP-14 to OP-16. The later of B2 and K2 adds
  the restored keys, and the later of B2 and number 3 of 0005 adds the restored downloads. B3. The download:
  OP-17. B4. The schedule: OP-12, OP-13.
- **Alerts:** A1. Delivery and failed services: OP-6 for them. A2. Indexers: OP-5, after number 5 of 0004.
  A3. Sends: OP-6, after number 3 of 0005. A4. Backup: OP-6, after B4.
- **Trail:** T1. Requests: OP-1, OP-2. T2. Downloads: OP-1, OP-2, after number 3 of 0005.
- **Calendar:** C1. Dates in the API: OP-3, OP-4. C2. The page: both in the browser.

## Known differences

Where Bloom does something else than the text above, or the text leaves something open. For each one, the
decision of the owner is open.

- **OP-6:** a backup that is too old opens its alert one hour after 2 intervals. So Bloom can first make the one that is
  due after a long stop. A backup that was cut off opens the alert only when the next one does not work either.
- **OP-7:** the matrix has 241 routes at the end of slice 3, and not 186.
- **OP-10:** the limit of 600 calls and the one for wrong keys count in each process. Two processes together allow twice
  as many ([ADR 0017](../decisions/0017-api-keys.md)).
- **OP-11, OP-14:** two kinds of records are in no backup: the sessions of Bloom at indexer sites, and what lets a site
  through its bot check. After a restore, a site begins again with the login that the operator entered, so a site with the
  cookie of a browser can need a new one.
