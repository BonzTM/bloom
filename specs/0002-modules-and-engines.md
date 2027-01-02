# 0002. Bloom as a set of modules, with replaceable engines

- Status: shipped for slices 1 and 2 on 2027-01-01, and for slice 3 on 2027-01-02. Each later slice waits for its own approved spec
- Owner: BonzTM
- Criteria approved by, on: BonzTM, 2026-12-31, for AC-1 to AC-3. The later criteria are approved with the spec that ships them

This is the umbrella spec. It sets the module map, the rules, and the order. Each module
gets its own spec before its code.

## Problem

The operator runs one media server and 14 apps around it. Settings, credentials, and
schedules are spread over these apps. They fail where they connect:

- A network upgrade on 2026-10-22 changed the addresses that the indexer app trusted. Every
  grab from the movie and series apps timed out, and the Usenet client got no jobs for 8
  days.
- A cleanup setting was off in the apps that import downloads. Blocked downloads dropped out
  of their queues, and 1.8 TB of files stayed behind in December 2026.
- The daily upgrade search ran out of memory in 15 attempts on 11 days in December 2026, while
  it called the series app. On 4 of these days the second attempt failed too.

Nothing finds new books or audiobooks. The app that did was retired in December 2026, and
only the library and player apps remain.

## Outcome

Bloom finds, chooses, imports, and organizes media by itself. Only the download clients and the
media servers stay outside. Every other job in such a stack has a place in the module map. When
a title does not arrive, one page says why.

Bloom is built from scratch, and the operator starts to use it when it is ready. This is not a
migration: no slice moves, changes, or stops another app.

## The Model

| Term | Meaning |
|---|---|
| **Platform** | what every module uses. Always on |
| **Module** | one area with its own data, pages, and health, such as Movies or Subtitles |
| **Engine** | what does the work inside a module. A **built-in** engine is part of Bloom. A **bridge** drives an outside app |
| **Library** | one collection inside a media module: a folder, a quality rule set, a numbering scheme, and an engine |

**4K and anime are libraries, not modules.** An operator can add "Movies 4K", "Anime", or
"Kids" without new code. This continues ADR 0008, which rejected a fixed 4K flag.

Rules for every module:

1. It owns its data, API routes, permissions, pages, workers, and health checks.
2. It names the capabilities that it needs, such as "a source of releases". It never names
   another module's internals.
3. The built-in engine is the goal. A bridge is for work that stays outside Bloom, which means
   the download clients. The bridges to Radarr and Sonarr that requests use today stay.
4. A built-in engine can still need other modules, such as Downloaders.
5. A new module starts off, and has a switch in Settings. The features that Bloom has today
   stay on and have no switch. One can get a switch later, in its own spec.
6. A library keeps its own copy of a title. An ordinary copy and a 4K copy can exist side by
   side, as request profiles with **Keep a separate copy** allow today (ADR 0011).

## Module Map

Today: **Yes** is in Bloom now, **Part** is incomplete, **No** is absent.

### Platform

| Part | Today | Target |
|---|---|---|
| Accounts, roles, sign-in | Yes: password, media server, OpenID Connect | API keys for each person, two-factor sign-in, age limits for children |
| Notifications | Yes: Discord, email, webhook | ntfy, Gotify, Telegram, Pushover, web push; health alerts; requests from a chat |
| Media servers | Part: Jellyfin | Emby and Plex, as `docs/requirements.md` allows; audiobook, book, and music servers; tell a server to scan after an import |
| Metadata | Part: TMDB, OMDb | TVDB numbering, music, books, audiobooks. Every source is replaceable |
| Activity and health | Part: service health, request progress | one trail for each title, checks for each connection, alerts, metrics for each module |
| Setup | Part: history import, first-run checklist | guided setup for each module. Media files that already exist can be added in place, with a preview. Settings can also come from files, so that they can live in Git |
| Backup | No | scheduled backup and tested restore |
| Compatible API | No | tools made for Radarr, Sonarr, and Lidarr can use Bloom. Soundspan could then request albums from Bloom as it does from Lidarr. Every call has the permissions of the account that owns the key |
| Modules | No | a switch for each new module, engine choice, health. Outside plugins later |

### People and viewing

| Module | Today | Target | Comparable app |
|---|---|---|---|
| Invites and people | Yes | close the remaining gaps | Wizarr |
| Statistics | Yes | close the remaining gaps | Jellystat |
| Discovery | Yes: movies, series | music, books, audiobooks; release calendar; suggestions from what people watch | Seerr |
| Requests | Yes: movies, seasons, quotas, profiles | episodes, music, books, audiobooks, removal, problem reports, watchlists and outside lists | Seerr |

### Media

Each one keeps a wanted list, searches, upgrades, imports, renames, and organizes files.

| Module | Today | Target | Comparable app |
|---|---|---|---|
| Movies | Part: sends requests | full, with 4K, editions, and collections as libraries or versions. A library can have its own metadata source, for example for adult titles | Radarr |
| Series | Part: sends requests | full, with anime, daily shows, specials, and season packs | Sonarr |
| Music | No | artists and albums, from indexers, streaming services, and Soulseek | Lidarr, Tidarr |
| Books | No | authors, series, ebook formats | none to get them; Grimmory organizes |
| Audiobooks | No | authors, narrators, series | none to get them; Audiobookshelf plays |
| Comics | No | series, volumes, issues | none |
| Games | No | titles and platforms | none |
| Live TV | No | channel lists, guide, recordings that go to a library | Dispatcharr |

### Getting and keeping

| Module | Today | Target | Comparable app |
|---|---|---|---|
| Indexers | No | one list of sites, limits, health, and search for all media. Instant release announcements, and help with bot checks | Prowlarr |
| Downloaders | No | one queue for every client, with retry, block, unpacking, and cleanup of stalled or leftover files. Sharing one download on several trackers. More clients are added as bridges | SABnzbd, qBittorrent |
| Quality rules | Part: selects a profile | rule sets and scores, community guide sync, an explanation for each choice | Recyclarr |
| Upgrades | No | search a few titles each day until the library meets its rules. Get the next season while someone watches | Upgradinatorr |
| Subtitles | No | languages, sites, scoring, timing repair, translation | Bazarr |
| Cleanup | No | rules for unwatched or old titles, with preview, protection, and a delay | Maintainerr |
| File care | No | find damaged files, remove unwanted tracks, convert formats. The original stays until the new file is checked | none in the stack |
| Extras | No | trailers, posters, and information files beside the media | none |

## Acceptance Criteria

These cover the module system. Module specs add their own. The owner approves AC-1 to AC-3
now, for slice 2. The others set the direction. The spec that ships one can make it stricter,
not weaker, and the owner approves it there. AC-12 and AC-13 are withdrawn.

| ID | Slice | Given | When | Then | Proof |
|---|---|---|---|---|---|
| AC-1 | 2 | installations with accounts, roles, profiles, requests, and history, one on each database | they upgrade | every record, permission, page, and route is the same as before, apart from the new status in AC-3. All background work goes on: watch tracking, library sync, imports, sending requests, availability, notifications, and end dates. A person whose end date passes loses access on time, and a media-server administrator is not changed | record comparison on both databases, the earlier runtime check, and one observed result for each kind of background work |
| AC-2 | 2 | the installations of AC-1 after new requests: one waits for approval, one is approved and not sent, one was accepted by the download manager but not yet recorded, and one is finished | the operator goes back one version as the upgrade guide says | the older version starts and has every record. The waiting request still waits and is not sent. The approved and the interrupted request each end up at their download manager once. The finished one is not sent again. An interrupted movie or season search can run once more | record comparison, then titles and search commands counted separately at a test download manager, after the lease ends |
| AC-3 | 2 | two download managers that work | one stops answering for 2 minutes | only that connection shows a failure, with its time. The other shows none and still takes an approved request. Every page that does not need the failed one works, and `/readyz` stays `200`. When it answers again, the failure clears within 2 minutes | running program, with the second manager as control |
| AC-4 | 3 | an installation without the new modules | it upgrades | each new module is off. It has no pages, its routes answer `404` with `module_disabled`, and it makes 0 outside calls in 10 minutes | running program, call count against a run with it on |
| AC-5 | 3 | a new module is on and has work in progress | the operator turns it off, restarts Bloom, and later turns it on | it stays off after the restart and makes 0 outside calls. Then its records are there, and no work is lost or runs twice | running program, records and calls |
| AC-6 | 3 | a module needs something that nothing provides, or is the last to provide something that another module needs | the operator turns the first on, or the second off | the answer is `409` and names what is missing or which modules need it. Nothing changes | API test for both directions |
| AC-7 | 3 | an account without `admin.settings` | it tries to turn a module on or off, or to change an engine or a library | the answer is `403`, and the security log has the attempt | API test, with an administrator as control |
| AC-8 | 3 | every indexer fails for 30 minutes | 5 more minutes pass | the operator has one alert, not one for each title | running program |
| AC-9 | 3 | an approved request that did not arrive | the operator opens the title | one page lists each step with its time, and names the step and the connection that failed | browser check |
| AC-10 | first with API keys | keys of an account without a permission, of an account that may use only its own records, and of an approver, and a revoked key | each calls the native and every compatible API for its own record and for another person's | each key can do what its account can do on the web page, and nothing more. The revoked key gets nothing. A route of a module that is off is refused | the same table of keys and records on each API |
| AC-11 | 5 | a cleanup rule and a title that it matches | the rule runs | only files that the preview listed are deleted, after the delay. A title that is protected, or watched during the delay, stays | file list and contents before and after |
| AC-14 | 5 | an ordinary movie library and a 4K one, both with the built-in engine | a person asks for a title in one, it arrives, and then they ask for it in the other. This is done in both orders | each library has exactly one copy, by its own rules. A copy in one library does not count for the other. A change in one does not touch the other. Request profiles that use Radarr or Sonarr keep the rule of ADR 0011 | running program, both orders |
| AC-15 | 5 | one download and one import running | Bloom stops at any step, then starts again | each job is finished once. No job is lost or runs twice, and existing files are intact | stop at each step, then compare jobs and file contents |
| AC-16 | 5 | an import that replaces a file | it fails, stops halfway, or the disk is full | the earlier library file and the download both stay until the new file is complete and checked | the fault at each step, then file contents |

These commands prove the criteria of slice 2 on a built program, on both databases, with
stand-ins for every outside service:

| ID | Proof |
|---|---|
| AC-1 | `make verify-upgrade`, and `make verify-workers` for an installation without a past |
| AC-2 | `make verify-upgrade`. `scripts/verify-workers.sh --upgrade --real-lease` also waits for the real end of the ten-minute lease |
| AC-3 | `scripts/verify-workers.sh --outage`, which keeps one download manager away for the full 2 minutes. `make verify-workers` has a shorter outage |

A spec that adds a switch to a feature of today must also cover these cases:

- **Invites and people:** an end date that was set still ends access on time. A media-server
  administrator is never changed.
- **Requests:** a request that the download manager accepted, but Bloom did not record, is not
  lost and not added twice.
- **Going back one version:** the older version has no switches, so it runs everything again.
  Bloom says so before the step back.

## Non-Goals

- Playing, reading, or streaming media. Dedicated servers do that.
- A built-in download client. Bloom drives SABnzbd, NZBGet, qBittorrent, and others like
  them, and debrid services count as such. This can change later, in its own spec.
- Podcasts, dashboards for other apps, and phone or TV apps.
- Several operators, or a hosted service.
- Outside plugins in the first version. Modules ship inside the one binary.
- A metadata service that Bloom hosts for its users. Operators bring their own keys.
- Themes, translations, access for AI apps, and shared setting templates. Each can
  get its own spec later.

## Must Not Change

- One binary, one image, one web app, one sign-in.
- SQLite and PostgreSQL stay equal (ADR 0004).
- Existing API routes, error codes, and permission names.
- An API key never has more authority than its account (ADR 0006).
- Request profiles keep their target and their separate-copy rule (ADR 0011).
- Credentials stay encrypted, and the API never returns them (ADR 0006).
- Bloom deletes no media file unless the operator turned on a rule or confirmed it. A failed
  or unfinished import deletes nothing.

## Decisions

The owner decided these on 2026-12-31.

| Question | Decision |
|---|---|
| Does Bloom take over what Radarr, Sonarr, and Lidarr do? | Yes. It is the goal: search for releases, choose one, hand it to the download client, then import, rename, and organize the files. |
| Is this a migration? | No. Bloom is built from scratch, and the owner starts to use it when it is ready. Nothing is moved from other apps, and none is stopped as part of this work. |
| Which built-in engine comes first? | Movies. |
| Does Bloom get bridges to other apps, such as Prowlarr or Bazarr? | No. Bloom does that work itself. Only the download clients get new bridges. |
| Where does Bloom's music work end? | Bloom takes the role that Lidarr has now: it gets and organizes albums. Soundspan can use Bloom as it uses Lidarr now. Its own Soulseek downloads are not in use and are not part of this. |
| What stays out of Bloom? | Of the whole stack, only the download clients, for now: SABnzbd, NZBGet, and qBittorrent. Everything else has a place. Bloom may take over that work one day if it makes sense, but that is a long way off. |
| Do the features of today get an on and off switch? | Not in slice 2. New modules get one. |

## Assumptions And Open Questions

| Question | Default that applies without an answer |
|---|---|
| When do the requirements change? | Together with this spec, with [ADR 0012](../decisions/0012-modules-in-one-binary.md) for the module model. |
| Do books wait for the movie engine? | Yes. They use the same search, download, and import. |

## Slices

Each slice is useful if the work stops there.

| Slice | Result | Comparable apps |
|---|---|---|
| 1. Finish what exists | a separate spec lists the gaps in invites, statistics, and requests. The slice is done when each one is closed or dropped by the owner | Wizarr, Jellystat, Seerr |
| 2. Module system | the features of today become modules inside. Nothing changes for the operator, except that a failed connection shows | none |
| 3. Supply | search on indexers, and bridges to the download clients. One queue, title trail, calendar, alerts, API keys, and backup. Specs [0004](0004-module-switches-and-indexers.md), [0005](0005-downloaders.md), [0006](0006-trail-alerts-keys-and-backup.md), and [0007](0007-sites-without-an-api.md) | Prowlarr |
| 4. Quality rules | rule sets that rank the results of a search and explain the order | Recyclarr |
| 5. Movies | the first built-in engine: search, choose, hand to the download client, import, organize, upgrade, and clean up. The compatible API for movies | Radarr, Upgradinatorr, Maintainerr |
| 6. Series | the same for series, with anime and daily numbering | Sonarr |
| 7. Books and audiobooks | the same for books, on the shared parts | none |
| 8. Music and subtitles | one spec for each. The order is open | Lidarr, Tidarr, Bazarr |
| 9. The rest | comics, games, live TV, file care, and extras. One spec for each, when the owner wants it | Dispatcharr |

Platform targets that no slice names, such as two-factor sign-in, get
their own specs at any time.
