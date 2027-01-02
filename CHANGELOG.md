# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Every operator-visible change (configuration keys, migrations, ports, API
contracts) gets an entry here.

## [Unreleased]

### Security

- The web app no longer keeps a password, an email address or a confirmation code in memory
  as part of a finished change while the page is open. This concerns the password change,
  new accounts, the link to a media user, and the own contact.
- Without a network, a form of the web app that sends a password, a key or a code fails at once
  and says so. Before, it kept what was entered and sent it when the network came back.
- Opening an invite link in a browser no longer writes its code into the
  exported trace of the page request.
- `GET /api/v1/exports/watches` requires `stats.read.all` in addition to
  `admin.settings`, because the archive holds everyone's watch history. A
  notification channel that subscribes to `playback.session_started` needs it too.
  Operators with `admin.settings` alone lose both until they get the permission.
- Creating a password reset link for a media user, disabling or deleting them, and
  setting an end date need every permission of the Bloom account that they can sign
  in to. Each of these ends their Bloom sessions from media-server sign-in. While a
  server's sign-in is on, a reset link also needs `stats.read.all`.
- An end date that would lock out the last account that can manage roles stays
  scheduled, with the reason on the person's page, until another such account exists.
- An account linked by an invite is never matched by username on another server.
  Migration 00038 applies this to existing accounts too, so a match that such an
  account had on another server stops serving statistics until it is linked again.
- The image builds with Go 1.27.5 and `golang.org/x/net` 0.65.0, which
  close reachable flaws in the HTTP server and client (GO-2026-6859,
  GO-2026-7051, GO-2026-7052). The web app uses `react-router-dom` 7.18.8,
  and the frontend build tooling resolves patched releases, including Vite
  8.3.7.
- The image builds with Go 1.27.3, which distrusts compromised
  intermediate certificates in `crypto/x509` (GO-2026-6809). Email
  delivery over TLS verifies certificates through that package.
- The image builds with Go 1.27.2 and `golang.org/x/net` 0.60.0, which
  close the advisories the vulnerability scan reports for 1.27.1 and
  0.58.0. Frontend build tooling resolves patched `brace-expansion` and
  `source-map-js` releases.

### Changed

- A message about a request goes to each channel once. Before, a channel got one for each
  person who wanted it, and none when nobody did. People who want the event are mentioned on
  Discord and get their own email at their confirmed address. Someone who turned the event off
  is not mentioned and gets no email, and the message does not say that they asked:
  `requester_username` is then empty in webhooks, and templates show "Someone". Playback
  messages stay as they were. The metric for deliveries has the new outcome `dropped`, for
  an own email whose recipient removed their address.
- Bloom has a license: the GNU Affero General Public License v3.0 (`AGPL-3.0-only`).
- **Breaking:** the API calls the history-import source for backups of another statistics
  tool `statistics_backup`. A request with the earlier value gets `422`. Stored history
  and exports from earlier versions keep working. An older Bloom skips these watches when
  it imports a newer export. The import metrics use the new value as their `source` label.
- The Imports page describes the backup file that it takes.
- The Imports page loads when a job came from Jellyfin play state (`jellyfin_userdata`).
- SQLite works with a new Docker named volume: `/data` in the image belongs to the
  user that Bloom runs as.
- The README is a short guide for operators. Details moved to one page for each topic in
  `docs/`, and `docs/configuration.md` lists every setting.
- `.env.example` shows the real session defaults, `720h` and `168h`. A copy of the
  earlier file shortens sessions to 24 hours, or 30 minutes without use.
- The development `docker-compose.yml` applies the migrations and creates `admin`.
- `GET /api/v1/metadata/search` returns `request_state` and `availability` with
  every title, and `RequestStatus` gains `cancelled`.
- Settings pages and the invites page open on their list. One button at the
  top opens the form for a new entry.
- Activity and Recent history share one table with fewer columns. A watch's
  title opens its details, which now include where the record came from.
- Playing-now cards keep the message and stop controls inside Stream details.
- Dates from the last week read as relative times, with the exact time on
  hover and for screen readers.
- Home shows an administrator a setup checklist until a media server and a
  TMDB token are in place.
- Row buttons show only their action. Screen readers still hear which entry
  the button acts on.
- Focus stays near a control that a delete or a closed form removes.
- Only an administrator who holds every permission of an account can change its
  media-user links, because a linked media user may sign in as the account.
  Creating a link also needs `stats.read.all`.
- Linking accounts to media users with an equal username is a setting for each
  media server. It stays on for servers registered before this release and is off
  for new ones, so an operator with single sign-on who adds a server must turn it on.
- Single sign-on claims no longer remove the role of the last enabled account that
  can sign in and administer roles. The role goes once another such account exists.
- A media server's Rotten Tomatoes critics score is read from the library
  catalog's items for the title, by TMDB ID, so a title the media server
  stores under another name keeps its owned score instead of spending OMDb
  quota. A title the catalog has not synced yet is still found by name.
  Migration 00032 adds a partial index on catalog movies and series by TMDB ID.
- Watch exports compress every ZIP entry. The `bloom_export` import accepts only
  a compressed Bloom ZIP whose entries use Deflate, so archives written before
  this change and bare JSONL files must be exported again.
- The sidebar lists each area once: Home, Discover, Requests, Playback,
  Statistics, Libraries, Users, Settings, and About. An area with several
  pages shows them as tabs above the page, such as Media servers, Download
  managers, Request settings, Notifications, and Imports under Settings.
  `/admin` opens the first administration page the account may use.
- The signed-in account is an avatar button in the top bar that opens a
  small menu with the account's own pages, My statistics and My
  notifications, and sign-out.
- The interface uses one gray palette with solid surfaces, a single indigo
  accent, and the Inter typeface, which ships with the app. A page is one
  column of sections separated by space; only objects carry a surface:
  forms, tables, posters, cards, and stat cards. Discover rows run to the
  page's edges, posters grow on hover, and a title's backdrop fills the
  top of its page. Motion follows the system's reduced-motion setting.
- The server version sits at the foot of the sidebar and on the About
  page.
- The watch page reads the watch itself, so a shared or bookmarked link
  shows the card with artwork and facts, not only what happened.
- Playing-now cards show who, what, how far, and one line of where and how;
  the stream details moved to the watch's own page. A watch's page opens
  as a card with artwork, the person, and the facts that matter, followed
  by what happened; the raw sample table is gone.
- Select menus follow the page's colour scheme, so their option lists no
  longer draw light text on a light background.
- The signed-in home page is a dashboard: what is playing now, what is
  trending this week, and the account's own requests. Signed out, it says
  what Bloom does and offers sign-in. The sign-in page carries the brand.
- Browser sessions now last 30 days and end after 7 days without a request,
  up from 24 hours and 30 minutes. Sessions are database rows, so they
  survive restarts either way; `BLOOM_SESSION_LIFETIME` and
  `BLOOM_SESSION_IDLE_TIMEOUT` still override the defaults.

### Fixed

- Opening a library, a list of people, or the test of a media server no longer fails with `503` when another
  page loads its posters at that moment. Such a call now waits up to 2 seconds for its turn at the media
  server, a signup up to 1 second, and both come before the posters that wait.
- **Settings → Indexers** says when the state of the bot-check helper could not be refreshed, and from
  when the shown one is, as the pages of the other connections do.
- A web page of a site without an API that takes Bloom too long to read now has the reason `timeout`,
  as a list of results has, and no longer `malformed`. So a cookie that still works, or a right address, is
  not reported as wrong. When it is only the page of one file, the site keeps its good state, and the
  download ends after three tries as before.
- On PostgreSQL, the pages of a library, the statistics, and the activity of one library no longer fail or take
  many seconds in the first minute after a large sync, an import, or a restore, which began at about 10,000
  titles. With PostgreSQL 18, the genres of a series library were slow all the time.
- SABnzbd no longer refuses, pauses, or fails a release that it never had. This happened when it
  had a folder for backups of NZB files and a setting for duplicates, because Bloom gave every file
  the same name.
- Signing in with OpenID Connect works when the provider also publishes a signing key that
  Bloom cannot use, such as one on the curve secp256k1. Before, that one key made every
  sign-in through the provider fail.
- The security log names the part of Bloom for every refused request. Before, it had
  `route:unmatched` for 54 routes, such as those of the calendar, people on a media server,
  the library, and reports of problems. New names are `route:library`, `route:calendar`,
  `route:alerts`, and `route:connections`.
- The security log also names the part of Bloom when it rejects a change that another website
  sends. Before, it had `route:unmatched` for many routes, such as those of indexers, download
  clients, API keys, and the stop of a playback.
- On SQLite, the log no longer says "database is busy" when the time of a request was over before
  it asked the database, for example after a slow password check on a busy computer. It says
  that now. The answer is still `503`.
- `bloom restore` says that a file is damaged also when the damage made a value that the database
  refuses, such as a date. The exit code is 6. Before, it could be 1 or 8.
- A form that checks a service before it saves takes no changes while it does. Before, what
  was typed during a slow save of a site, a media server, a download manager, a notification
  channel or a metadata key was lost with the form. Cancel still works.
- The page of the indexers no longer shows the result of a test after the site was changed or
  removed, and offers to allow another host only for the address that named it. The page of
  the notification channels forgets a test in the same way.
- One bad text from a media server no longer stops the recording of playback, a library sync,
  the list of users, or a history import for everybody. Before, a zero byte in the name of a
  player app stopped all recording on PostgreSQL, and invalid UTF-8 or a name of 1 MB stopped
  it on both databases. Bloom now removes zero bytes, replaces other control characters in the
  names of a session or a history row by a space, and cuts such a name after 500 bytes. A
  play whose title has nothing readable gets its type as the title. Only a
  session, item or user with an invalid identifier is skipped. Because of it, Bloom ends no
  watch before the resume window is over, archives no item and links nobody by name. The log
  says `media server record skipped` with the reason.
- Two equal genres of one item no longer stop a library sync.
- Bloom imports its own export again when SQLite had stored a zero byte, or when a stored
  device ID is invalid. It leaves that device ID out. The history, the CSV
  download and new exports show older names repaired.
- A library sync or a history import that starts while Bloom is at its limit of four calls
  to a media server waits and then goes on. Before, the sync showed as failed until the next
  interval, and the import for good. Pages and pictures come first. A signup cleanup or an
  end date that finds Bloom busy, or that a shutdown stops while it waits, is tried again in
  the next pass. That counts as an attempt only when a change had already begun.
- Changing or deleting a person, or creating their password reset link, answers `404` when no
  media server has the ID. Before, it answered `500`. The same holds for each write that runs
  while its media server is deleted.
- On SQLite, a sign-in or another request no longer fails after 5 seconds because other
  writes keep getting in first. Writes now take turns in the order of arrival. When the
  database stays locked for too long, for example by another program, the answer is 503
  with the code `unavailable` instead of 500, and the log says why.
- Opening a page no longer writes to the database for each request. Before, every request
  of a signed-in person moved the end of the session, and waited for all other writes. On a
  slow disk with SQLite, a page could therefore take seconds or answer `503`, although it
  only reads. Bloom now moves the end only when it changes by 1 % of
  `BLOOM_SESSION_IDLE_TIMEOUT`, so a session can end up to 1 % earlier.
- A request that runs out of time answers `503` with the code `unavailable` instead of `500`,
  on SQLite and PostgreSQL. This covers a slow database, a slow password check and a slow
  identity provider. The log line of the failure now has `"status":503`.
- When only the new end of a session cannot be saved, the person gets the page that they asked
  for. Before, a finished answer became an error. The log has the warning `renew session idle
  expiry failed`, and the next request tries again. A failed sign-in, sign-out or password
  change is still an error.
- On SQLite, the search for old uploads of imports no longer makes other changes wait. It ran
  every 10 seconds, and read through each upload that had no import yet.
- On SQLite, a change that was stored no longer answers `503` when the disk needs longer
  than the time limit of the request. Before, deleting a media server could fail in the
  answer and in the audit stream although it was gone.
  This also holds for a change of a single record, such as asking for a library sync. One that
  reads its record back, such as revoking an invite or confirming an email address, could
  rarely still fail in the answer. It no longer does.
- On PostgreSQL, deleting a media server while a library sync, an import or other work for it
  runs no longer answers `500` because of a deadlock. The same holds for a change of its
  exclusions while a library sync ends, which could also make that sync fail. The log line of
  a failed request now has its `request_id`.
- On PostgreSQL, asking for the confirmation of an email address while the account is deleted
  can no longer end in a deadlock.
- Deleting a media server also ends the sessions of people who signed in with it. They gave no
  access any more, but stayed in the list of sessions.
- Deleting a media server that ever had an invite answers `409` with the new code
  `media_server_has_invites`, and the page says why the server stays. Before, it answered
  `500` without a reason. The audit event names the reason too.
- An import of Bloom's own export no longer counts plays twice. Bloom added every watch
  again that it had once imported, from any source. Now it recognizes each watch by the
  record that it first came from, also when the original source is imported before or after
  the export, and when the export went through another Bloom. When it is not certain that
  two records are the same play, both stay. Plays that an earlier version added twice stay
  too; [Export history](docs/statistics.md#export-history) tells how to find candidates.
- A play that an operator deleted does not come back through an export of another Bloom that
  knows it from another source.
- An import into a history with many watches of one person is faster. With 80,000 of them,
  a batch could pass its time limit, and the import failed.
- Bloom reads an export that has Jellyfin play state (`jellyfin_userdata`) with a library.
  Before, one such entry made the whole import fail with "source data is invalid". An older
  Bloom still refuses such a file.
- A signup at a slow media server no longer stops the rest of Bloom on SQLite. Bloom kept
  the only write slot of the database while it waited for the media server, so a sign-in
  could answer 500 and watches or library syncs could fail. Now no transaction is open
  during these calls, on SQLite and PostgreSQL.
- An invite no longer makes more people than it allows when the media server creates one
  after Bloom gave up waiting, or when Bloom stops during a signup. The use stays reserved
  until Bloom knows whether the person exists: two minutes, and then the next retry of
  unfinished signups. A signup also finishes when the person closes the browser.
- A signup no longer fails, and no longer deletes its new user, when an administrator
  changes that user at the same moment. It waits for the change and then finishes.
- A download manager that accepts calls and never answers no longer holds up the requests
  of another one. Bloom sent and checked requests one after the other, so each open request
  at the manager that hung delayed all others by 10 seconds or more. Now each manager gets
  its requests on its own, and sending does not wait for the check whether titles arrived.
- A request that was sent stays open when the download manager or the media server does not
  answer in time. Before, one check without an answer marked it as failed for good.
  The same holds when the certificate of the service is not valid: correct it, and the
  request goes on.
- A request goes to one download manager only, also when Bloom stops while it sends the
  request and its profile changes before the next try. Bloom repeats the try at the same
  manager with the same options. After a failure that the page shows, or when that manager
  was deleted, a new try uses the current profile.
- A late answer about an earlier try no longer marks a request that was approved and sent
  again as failed or available.
- The scores of a title appear while a Radarr does not answer. Bloom waits 2 seconds for its
  scores, then asks the next source. Before, it waited until the page gave up.
- The library pages open for an account with `stats.read.all` and without `admin.settings`. They
  used to deny access, because the names of servers and libraries need `admin.settings`. Such an
  account now gets the names from the statistics. A library that nobody has watched appears with
  its ID.
- Streams at the same time count a watch that was paused for more than two days and then
  played again. Migration `00040_played_intervals_index` adds indexes on playing
  intervals, so the chart stays quick on a long history.
- On SQLite, a library sync waits for another write to finish instead of failing and
  staying failed until the next interval. Starting an import and granting a role wait too.
  The wait ends at the `busy_timeout` in `BLOOM_DB_DSN`, except with `cache=shared`, where
  SQLite does not use that timeout. A `_txlock` that you set there stays as it is.
- A request through a profile from the settings page reaches Radarr or Sonarr. The page stores
  the names of the quality profile and the tags, and Bloom expected their numbers, so every
  such request failed before it was sent. Existing profiles work without a change. Approve
  a failed request again to send it.
- A link to a title that is no longer in the library opens a page that says so
  and shows who watched it, instead of an error. Its history route returns the
  watches recorded for it.
- A season or series counts the plays of its episodes. Library lists used to
  show a watched series with no plays, sort it last, and list it as not played
  in 90 days. Plays by genre and `days` windows follow the same rule, so a genre
  set only on a series counts its episodes. Migration
  `00033_descendant_rollups` corrects stored totals during the upgrade.
- A completed library walk writes only the items whose play totals change.
- Recalculating a server's play totals no longer stalls on PostgreSQL when its
  items arrived after the planner last gathered statistics, such as right after
  a second server is added.
- Deleting a request profile that requests still use answers `409` on
  PostgreSQL 18 as well, not `500`.
- A series request becomes available when every aired episode of its seasons is
  present, not when the first one arrives.
- An invite limited to chosen libraries can be accepted. Jellyfin sends
  library identifiers without hyphens, which Bloom refused when it applied
  the access, so every such signup was rolled back. Policy updates also keep
  fields a newer Jellyfin adds.
- Live playback now stores each item's library. The lookup asked Jellyfin in a
  way that never returns a library for an API key, so every new watch had none,
  and excluding one library stopped collection for the whole server.
- One unusable session no longer fails the whole playback poll. Bloom skips it
  and counts it in `bloom_playback_sessions_skipped_total`.
- A failed media server request logs its cause, such as `HTTP status 500`.
  Jellyfin HTTP 5xx answers count as unavailable, not malformed.
- A page full of posters no longer loses most of its images to `503`
  responses. An image request waits up to three seconds for one of the four
  per-server media-server slots, behind at most 64 other waiting calls, before
  it answers `503`. Other media-server calls still fail at once when the
  slots are busy.
- An image request no longer writes the session. It reads the session
  without extending its idle expiry and sends no cookie, so a page of posters
  does not write the session store once per image.
- Large watch histories can be re-imported when the compressed archive remains
  within the upload limit.
- A request for a series or movie that Sonarr or Radarr already manages
  keeps that title's quality profile, root folder, path, existing tags, and
  every field Bloom does not model; Bloom only turns on monitoring, monitors
  the requested seasons, and adds the request profile's tags. Sonarr searches
  each requested season whose files are incomplete or unknown after monitoring
  that season's episodes, so already-monitored seasons search correctly and
  retrying a failed search does not lose the search work.

- Registering a media server or a download manager, testing a channel, or
  storing the TMDB token no longer fails in the browser after ten seconds
  while the server finishes the probe and stores the result anyway; these
  requests wait up to a minute, a wait that still runs out is reported as
  an unknown outcome, and the list is refreshed either way.

- TMDB discovery and series pages tolerate additive fields, missing or null
  optional metadata, fractional ratings, and malformed individual list items.
  Missing dates now render with an unknown year instead of failing the row.

- A page with a Discover row no longer scrolls sideways: a hidden label
  inside the row sat far past the page's right edge.

- Registering a download manager through an address that a proxy or
  sign-on page fronts no longer reports a rejected API key; the probe
  recognises the HTML answer and says the address is not the instance.

- Enabling an account that was enabled already no longer signs the person out everywhere.
- A restart while a channel takes a message no longer sends that message a second time. A stop
  waits up to 5 seconds for the answer, and the database closes after the background work has ended.
- A message no longer arrives twice when the database is busy right after the channel took it.
- Bloom ends after `BLOOM_SHUTDOWN_GRACE` also when background work hangs, and says so in the log.
  A mail server that goes silent no longer holds up a stop.
- When the clock of the server goes back while a service fails, the service no longer shows as
  working for up to 30 seconds, and the time until its alert no longer starts again.
- Something that was made a few seconds ago reads "just now", and no longer "in a moment".
- The page of one library no longer shows the ID of the library as its title while the name loads or when
  it cannot be loaded. It then says so and offers **Retry**.

### Added

- API keys for scripts. A key acts as the account that made it. It goes into `X-Api-Key` or
  `Authorization: Bearer`, ends after 30 or 90 days, a year, or never, and can be revoked. It cannot
  end sessions, or change how or whether anybody signs in. Make one under **My account**
  ([guide](docs/api.md#sign-in)).
  Migration 00049 gives the new permission `api_keys.manage.own` only to the `owner` role.
- Bloom records each step of a request with its time, for as long as the request exists. A step
  that failed has the reason and the connection. `GET /api/v1/titles/{kind}/{provider}/{provider_id}/trail`
  returns the steps of all requests for a title. It needs `requests.read.own` or
  `requests.approve`. Only approvers see the names of connections and people. Migration 00055
  adds the record. Older requests show the times that Bloom still has.
- **Steps** beside a request shows where it is, or where it stopped, and names the connection that
  failed. It also says when a title has no download, and when a service did not answer a check.
  For that, Bloom reads the queue of each download manager once for each check. Migration 00060
  adds the time.
- The steps of a title also have the downloads that Bloom itself sent for it, with what became of each
  one and when, as `downloads` in `GET /api/v1/titles/{kind}/{provider}/{provider_id}/trail`. Only
  approvers see which client or site failed, and only with `downloads.manage` also the release and its
  folder. A download from a free search has no title, so it is not there. The steps no longer say that
  a download manager has no download while Bloom loads the title itself.
  **Steps** beside a request shows them in the web app.
- Bloom knows when a title comes out. Once a day it reads the release dates of requested
  titles, followed titles, and series in the library that have not ended, from TMDB and for
  `BLOOM_METADATA_REGION`. It reads at most 1,000 titles, and makes at most 4 calls a second.
  `GET /api/v1/calendar` returns the dates that a person may see, with their age and the number
  of titles that were left out or skipped. It needs `requests.create` or `requests.read.own`.
  Migration 00048 adds the record.
- **Calendar** shows these dates on a page, a month at a time, and as a list on a phone. It says
  how old they are, and which titles are missing.
- While the module `indexers` is on, Bloom downloads the public definitions of sites without an
  API from GitHub, and keeps them in the database. It needs `github.com` and
  `codeload.github.com` over HTTPS. While the module is off, it makes no call.
  Migration 00058 adds the tables.
- An administrator can see that set, name another source, or upload a `.zip` archive, through
  `/api/v1/indexers/definitions`. Each change is in the security log as
  `definition_source.update`, `definition_source.retry`, or `definition_set.upload`.
- Bloom looks once a day for a newer set of definitions at its source. **Use the set before** and
  `POST /api/v1/indexers/definitions/before` go back to the last one (`definition_set.restore` in the
  security log). Migration 00066 adds two columns.
- A site that comes from a definition takes a newer one by itself, after that one has worked with the login
  that is stored. A site that fails with it, or has another address there, goes on with its copy, and the API
  says why. Migration 00067 adds columns.
- **Settings → Indexers** says why such a site is not on the newest definition. **Review** shows its new
  address or its other settings, and the site takes them after you entered the login again and it works
  (`GET /api/v1/indexers/sites/{id}/form?version=newer`). **Try again** is
  `POST /api/v1/indexers/sites/{id}/definition/retry`, which the security log has as
  `indexer_site.retry_definition`.
- AlphaRatio, AnimeZ, AvistaZ, BroadcastheNet, BrokenStones, CinemaZ, DesiGaane, DICMusic, ExoticaZ, FileList,
  GazelleGames, GreatPosterWall, HDBits, IPTorrents, Orpheus, PassThePopcorn, PrivateHD, and Redacted can be added
  as sites. Bloom knows them without a definition, so they are in the list before the first download too. They
  were not tried at the real sites: see the guide.
  The reasons `unknown_answer` and `limit_or_key` of `indexer_check_failed` and `indexer_site_waits`
  are new.
- `GET /api/v1/indexers/definitions/sites` lists the sites without an API that Bloom knows, and why it
  cannot use some of them yet. `POST /api/v1/indexers/sites` adds one that answers in JSON or XML, or
  with web pages, with the key, the password, or the cookie of a browser that its definition asks for.
  Bloom opens the page of a result when only that leads to the file.
  When a site changes its cookie, Bloom goes on with the new one. Migration 00069 adds two tables. A backup
  does not have these sessions.
  A site can also take a name and a password. Bloom signs in by itself, and never sends a refused password again
  without a confirmation: `409` with `login_was_refused`, and `confirm_login` for a test or a change. The new reasons
  are `login_refused`, `login_unclear`, `login_paused`, when it went out as often as it may in a
  day, and `needs_code`, when the site also wants a new code of an app. Bloom
  fills in the login form of a site. When that has a picture that a person has to read, **Settings → Indexers** shows
  it, and the API answers `409` with `indexer_picture_needed`, the `picture`, and a `ticket` for the same request
  once more. The new reasons are `needs_picture`, `picture_unusable`, and `login_or_picture_refused`. Bloom never
  reads a picture itself. `no_login_form` says that its page does not have that form, and
  `login_elsewhere` that the form leads to another host, which never gets the password. `409` with `indexer_signed_in_again` says that signing in took the whole time.
  When a bot check stands before a site, with or without a definition, Bloom says so and waits as after any failure. Before, it took
  that for a refused key or an old cookie. The reasons are `needs_helper`, and `bot_check_elsewhere` for a host with the files.
  `indexer_check_failed` has the new reason `needs_cookie`. Migration 00064 adds a table. An older version
  shows these sites as off and does not call them.
- A site of the list that has a bot check can use a helper that you run yourself. Set it up under **Settings → Indexers**, or
  with `PUT /api/v1/indexers/helper`, and choose it in the form of each site (`use_helper`). The helper gets only
  the address of a page, and never a login ([guide](docs/indexers.md#sites-with-a-bot-check)). While the helper is away, one
  alert tells about it, and its sites have none of their own. The new reasons are `helper_unreachable`, `helper_failed`,
  and `bot_check_stays`. `409` with `indexer_bot_check_running` says that the helper is still at the site. Migrations
  00068 and 00075 add the address, the choice, and what the helper got, which a backup does not have.
- **Settings → Indexers** adds and changes such a site too. **Add site** has a list that you can
  search by name, kind, and language.
- New areas of Bloom start off, and an administrator turns each one on. `GET /api/v1/modules`
  lists them, and `PUT /api/v1/modules/{name}` switches one, with `admin.settings`. The answer
  takes about 4 seconds, because then every process knows the change. While a module is off,
  its routes answer `404` with the new code `module_disabled`. Each change is in the security log
  as `module.enable` or `module.disable`. Migration 00050 adds the switches. The first modules are
  `indexers` and `downloaders`. **Settings → Modules** switches them. `downloaders` needs
  `indexers`: a switch that would break that gets `409` with `module_missing` or `module_in_use`.
  An older version does not know every module, so it can leave one on without the one that it needs. Then
  it counts as off, and `GET /api/v1/modules` names in `missing` what to turn on.
- An administrator can add SABnzbd 4.2 or later, NZBGet 16 or later, and qBittorrent 5.0 or later,
  through `/api/v1/downloaders/clients`. Bloom saves a client only after it signed in there and found
  its category, and otherwise says what is wrong with the new code `download_client_check_failed` and a
  `reason`. Keys and passwords are encrypted and never returned. Each change and each test is in the
  security log as `download_client.create`, `.update`, `.delete`, `.test`, or `.check`. While the module
  is on, `GET /api/v1/connections` shows their state, with the new kind `download_client` and the new
  failure `misconfigured`. After a refused login at qBittorrent, Bloom waits for a test or a change, so
  that qBittorrent does not ban it. Migration 00057 adds the clients.
- **Settings → Download clients** adds, changes, tests, and removes them, and shows the categories that a
  client has. It is in the menu while the module works ([guide](docs/download-clients.md)). **Settings →
  Modules** names what to turn on when a module is on but does not work.
- Bloom sends a release from a search to SABnzbd, NZBGet, or qBittorrent, through
  `/api/v1/downloaders/downloads`, and follows its job there. It sends each one once: when the answer of a client is
  lost, the download is `uncertain`, Bloom looks for the job, and a person decides. It gets the file of a release
  only when the client is ready. This needs the new permission `downloads.manage`, and sending also
  `releases.search`. Migration 00065 gives it to the `owner` role only. Migration 00063 adds the downloads.
  Each send, second send, and end is in the security log as `download.send`, `.send_again`, or `.give_up`.
- **Remove…** under **Downloads** can also delete the files of a torrent, when you choose that in its question. It shows
  the files first, and deletes only those of this torrent, and only when nothing has changed since. It refuses when
  another torrent has one of them ([guide](docs/download-clients.md#follow-the-downloads)). In the API it is the `way`
  `delete_files` with the `fingerprint` of the question. The security log has it as `download.remove`.
- **Remove…** under **Downloads** also takes a torrent out of qBittorrent and keeps its files. When the site asked for a
  seeding time or a ratio, the question says so, and what the torrent has. The answer of `GET …/removal` has it as
  `seeding`. Migration 00074 adds the wish of the site to the results and the downloads.
- **Remove…** under **Downloads** takes a job out of SABnzbd or NZBGet and keeps its files. NZBGet would delete what it
  has of an unfinished job, so Bloom offers to pause that one, and leaves a failed one alone
  ([guide](docs/download-clients.md#follow-the-downloads)). `GET` and `POST`
  `/api/v1/downloaders/downloads/{id}/removal` do the same, with the new fields `removed_at`, `removal`, and
  `handled_how` of a download. Each removal is in the security log as `download.remove`. Migration 00072 adds them.
- A finished download that nobody dealt with for 14 days comes to **Needs you** under **Downloads**. **Handled** moves it,
  and each failed or missing one, to **Ended**, and changes nothing at the client
  ([guide](docs/download-clients.md#follow-the-downloads)). `POST /api/v1/downloaders/downloads/{id}/handled` does the
  same, with the new fields `ended_at`, `leftover`, and `handled_at`. Each one is in the security log as
  `download.handled`. Migration 00071 adds them.
- **Downloads** shows a download as **Stalled** when its client says that it downloads and no part came for a time, and
  as **Missing** when the client has the job no more. Each client has its own time under **Stalled after**, from 15
  minutes to 7 days ([guide](docs/download-clients.md#follow-the-downloads)). The API has the new fields `stalled`,
  `last_byte_at`, and `missing_since` of a download, and `stalled_after_minutes` of a client. Migration 00070 adds
  them.
- **Find releases** has **Send to** beside each result, for accounts with `downloads.manage`. One click sends the
  release to the download client, and with several clients Bloom asks which one
  ([guide](docs/download-clients.md#send-a-release)).
- **Downloads** shows everything that Bloom sent, with its state at the client, and apart from the rest what needs
  a person. There you can give a download up, or send an uncertain one again. It needs `downloads.manage`
  ([guide](docs/download-clients.md#follow-the-downloads)). `GET /api/v1/downloaders/downloads` has the new filter
  `view`, and a download the new field `sent_at`.
- Deleting a download client, or choosing another kind for it, gets `409` with the new code
  `download_client_in_use` while a download still needs it.
- An administrator can add the sites that Bloom will search for releases, with the protocols
  Newznab for Usenet and Torznab for torrents, through `/api/v1/indexers/sites`. Bloom saves a
  site only after it answered a search with the entered key and in the entered protocol, and
  otherwise says what is wrong with the new code `indexer_check_failed` and a `reason`. Keys are
  encrypted and never returned. Each change and each test is in the security log as
  `indexer_site.create`, `.update`, `.delete`, or `.test`. While the module is on, each site gets
  one light call after 15 minutes without another. Daily limits are stored, and apply once Bloom
  searches. Migration 00052 adds the sites.
- **Settings → Indexers** adds, changes, tests, and removes these sites. It is in the menu only
  while the module is on. See [Indexers](docs/indexers.md).
- A site that fails gets no call of Bloom itself for 1 minute, and for up to an hour after more
  failures in a row. A wait that the site asks for wins, up to 24 hours, and a refused key waits
  6 hours. `GET /api/v1/indexers/sites` has the `failure` with its reason, since when, and the end
  of the wait, and **Test** ends it. `PUT /api/v1/indexers/sites/{id}/enabled` turns one site off:
  it then gets no call. Migration 00056 adds the columns.
- Bloom counts the searches and files of each site in the last 24 hours, for its daily limits.
  Migration 00061 adds the table.
- `bloom backup` writes every record of one moment to one file, while Bloom goes on. `bloom
  restore` makes a new database from it, exactly as it was, in SQLite or PostgreSQL, and in the
  same version or a newer one. Everything that was removed after the backup comes back and works
  again. The new database is there only when all of it is ready. See
  [Back up](docs/install.md#back-up). Migration 00051 adds a table for the time of each restore.
- `POST /api/v1/indexers/searches` searches every site that is on, by ID where the site can, and
  `GET /api/v1/indexers/searches/{id}` and its `/results` show what each site answered. Results and
  the text of a search are deleted after 24 hours. Everybody sees only their own searches. This
  needs the new permission `releases.search`, which migration 00062 gives to the `owner` role only.
  New codes are `search_expired` and `too_many_searches`. See
  [Search for releases](docs/api.md#search-for-releases).
- Alerts for indexers. A channel with **Alerts** turned on hears when no indexer has given a good
  answer for 30 minutes, and when one has failed for 24 hours while another one works. Turning an
  indexer or the module off ends its alert without a message.
- **Block…** on the page **Downloads** and beside each result of **Find releases** blocks a release, so that nobody
  sends it again. The view **Blocked** lists who blocked what and when, and unblocks it. See
  [Block a release](docs/download-clients.md#block-a-release). In the API, this is `POST …/downloads/{id}/block`
  and `GET`, `POST` and `DELETE` below `/api/v1/downloaders/blocked`. Sending a blocked one gets `409` with the new code
  `release_blocked`, and the results of a search have `blocked`. Migration 00073 adds the table.
- **Retry** on the page **Downloads** sends the release of a failed or missing download once more, with the same
  title, and the row says why when that cannot work. In the API, this is `POST /api/v1/downloaders/downloads/{id}/retry`
  with the new code `download_cannot_be_retried`, and a download has the new fields `retry` and `handled_how`.
- **Find releases** searches all sites from a page, and from the page of a movie, a series, a season,
  or an episode. It shows what each site found or why it did not answer. See
  [Find releases](docs/indexers.md#find-releases). Accounts with `releases.search` can read the names of
  the modules and whether they are on, from `GET /api/v1/modules`. The details of a series have
  the new optional field `tvdb_id`.
- **Save** beside a release gets its file from the site, or its magnet link. `POST
  /api/v1/indexers/releases/{id}/file` does the same. It counts for the daily limit of files of the site. New
  codes are `indexer_site_waits`, with `until`, and `release_moved`. The security events have `release.save`
  with the site and the ID of the result, and not the title.
- Alerts. When a media server or a download manager has failed for 10 minutes, each notification
  channel with **Alerts** turned on gets one message, and one more when it has worked for 15
  minutes again. This is off for every channel. **Settings → Alerts** lists what is open. The
  channel API has the field `health_alerts`, the delivery log has the events `alert.opened` and
  `alert.ended`, and `GET /api/v1/alerts` has the same list. Webhook messages about alerts have
  `alert_id`, `alert_kind`, and `alert_since`.
  Migration 00053 adds the tables.
- **Settings → Backup** downloads the same file as `bloom backup`, for accounts with the new
  permission `admin.backup`. Migration 00054 gives it to the `owner` role only, because anyone who has
  the file can read the personal data and password hashes of everybody. The security events have each
  download and each refusal. A script can download it with an API key.
- `BLOOM_BACKUP_DIR` names a directory for one backup a day. Bloom reads each one back before it gets
  its name, keeps the newest 14, and deletes only files that it wrote. Without the setting, there is no
  daily backup. **Settings → Backup** shows the last good
  backup, one that is under way, and why one failed. See
  [Back up every day](docs/install.md#back-up-every-day). Migration 00059 adds the
  schedule and the list of its files.
- A notification channel with **Alerts** turned on gets a message when the daily backup fails, or when
  the last good one is too old, and one more 15 minutes after the next good backup. The kind of this
  alert is `backup_fails`.
- A notification channel with **Alerts** turned on gets a message when downloads are stuck at a client
  that works: it refused the last 3 releases, or for 10 minutes Bloom has not known whether it took
  one, or it has taken nothing because of a setting there, such as the merging of trackers in qBittorrent.
  There is one alert for each client. Its kind is `sends_stuck`.
- A library page shows how many movies and series the library had at the end of each day, and
  how many came and left.
- Bloom records when each movie and series comes to a library and leaves it.
  `GET /api/v1/media-servers/{id}/libraries/{library_id}/growth` returns the number of titles at
  the end of each day, and how many came and left, to accounts with `stats.read.all`. A change
  counts on the day of the catalog sync that finds it. Migration 00044 adds the record. Totals
  start with the first catalog sync that completes after the upgrade. Earlier days have additions
  only.
- Bloom checks each download manager and media server about every 30 seconds, and keeps
  since when one does not answer. Its settings page shows the state, and the home page
  lists what does not work. `GET /api/v1/connections` lists them for accounts with
  `admin.settings`. One slow answer does not count as a failure, and `/readyz` does not
  change. Migration `00045_connection_health` adds the table. An older version ignores it.
- The new permission `reports.manage` is for people who handle reports of problems with a
  title. The `owner` role gets it. Migration 00047 adds it and the tables for the reports.
- A request profile for Sonarr can be marked **For anime**. A series that TMDB marks as anime
  starts with that profile, and Sonarr gets it with anime numbering. Before, Bloom added anime
  as an ordinary series. Series that Sonarr already has keep their type. Request profiles gain
  `anime`, and title details gain `anime`. Migration 00039 adds the setting, off for every
  existing profile.
- The new permission `requests.auto_approve` approves an account's own requests at once.
  The account keeps its quota and cannot see or decide the requests of others. Migration
  00041 gives it to the built-in `owner` role only, in a way that the previous version
  ignores. `requests.approve` works as before.
- An operator writes help for new users on the media servers page, under **Signup
  help** in the panel that **Sign-in** opens. A guest sees it after signup, below the
  sign-in details. An account that is linked to the server finds it later under
  **Sign-in help** in the account menu. The text allows paragraphs, lists, emphasis,
  and web links.
- Each media server can have one help text for the people who sign up on it, up to
  10,000 characters. `GET` and `PUT /api/v1/media-servers/{id}/signup-help` read and
  change it with `admin.settings`. The answer to an accepted invite gains an optional
  `signup_help`, and `GET /api/v1/me/signup-help` returns the texts of the servers
  that the caller is linked to. Migration 00042 adds the column.
- **Requests > Followed titles** lists the titles that a person follows, with the state of each one,
  a way to stop, and a link to ask for it with `requests.create`. The API has
  `GET /api/v1/me/followed-titles` and `PUT /api/v1/me/followed-titles/{provider}/{provider_id}`.
- A movie and a series with the same TMDB number are followed separately. The subscription routes
  accept `kind`. Without it, they work as before. Migration 00043 stores the kind. Entries from
  before count for both until the person chooses in the list.
- The page of a title that the library has offers **Report a problem**. **Requests → Problem
  reports** lists the reports, and each report has a page with its comments.
- A notification channel can get one message for each new problem report, with the title and a
  link. This is off at first. The channel API has the field `problem_reports`, and the
  delivery log has the events `problem.reported` and `problem.resolved`.
- Each time a problem report is resolved, the reporter gets one message at each contact that
  they allow: an email at their confirmed address, on at first, and a mention in the shared
  Discord channel, off at first. Both are under **My notifications**. The new route
  `PUT /api/v1/me/contact/problem-reports` and the fields `problem_emails` and
  `problem_mentions` of `GET /api/v1/me/contact` hold that choice.
- People can report a problem with a title in the library: video, audio, subtitles, or
  something else, for the title, a season, or an episode. They and people with
  `reports.manage` can comment. The latter resolve a report and can open it again.
  Nobody else can read it. New routes under `/api/v1/problem-reports`, and the new codes
  `problem_already_reported`, `problem_report_limit_exceeded`, and
  `problem_report_comments_full`.
- People enter, confirm, and remove their email address under **My notifications**, and can
  remove their Discord ID there. A person with `users.manage` sets a Discord ID on the page of
  an account.
- The API keeps where Bloom can reach one person. People enter an email address and confirm
  it with a link that works once, for 24 hours, and only for their account. A person with
  `users.manage` sets a Discord ID. New routes: `GET /api/v1/me/contact`, `PUT` and `DELETE
  /api/v1/me/contact/email`, `POST /api/v1/me/contact/email/confirm`, `DELETE
  /api/v1/me/contact/discord`, and `GET`, `PUT`, and `DELETE /api/v1/accounts/{id}/discord`.
  Without an enabled email channel, entering an address gets `503` with the new code
  `email_not_configured`. Migration 00046 adds the tables.
- A library page lists its titles by default, with an item type, a name search,
  and a view of removed items, all kept in the page address. "Not played in"
  covers 30, 90, 180, or 365 days. A series page lists its seasons and a season
  page its episodes, each with plays and last play. Library cards show artwork,
  viewers, and the last play.
- Titles on the statistics pages link to their library page, and series show
  their poster.
- `GET /api/v1/media-servers/{id}/items/{item_id}/children` returns a series'
  seasons or a season's episodes. The library item list accepts `scope` and
  `q`, the stale list accepts `scope`, catalog library summaries report
  `unique_users` and `last_played_at`, and statistics titles carry an optional
  `item_id`.
- Movies and Series pages in the sidebar browse everything TMDB lists, with
  combined filters for genres, release years, original language, minimum
  rating, runtime, streaming service by country, and studio or network, and a
  choice of order. The filters live in the page address. The API gains
  `GET /api/v1/metadata/discover/{movies,series}`, `/watch-regions`,
  `/watch-providers`, and `/{studios,networks,keywords}/{id}` under
  `/api/v1/metadata`.
- People have pages: photo, biography, best known titles, and every title they
  worked on, once each with all roles. The cast and crew on a title page link
  there. The API gains `GET /api/v1/metadata/people/{id}`.
- A movie's title page links to its collection, which lists every film in
  release order and can request all missing films at once. Films go through
  the ordinary request endpoint a few at a time, each reports its own outcome,
  and a reached quota stops the rest. The API gains
  `GET /api/v1/metadata/collections/{id}` and an optional `collection` in a
  movie's details.
- Search finds people as well as titles, answers as you type, goes past the
  first page, and marks titles you requested. The top bar suggests titles and
  people in a list the arrow keys move through. `GET /api/v1/metadata/search`
  accepts `kind=person` and `cursor`, and its answer gains `people`,
  `next_cursor`, and a `request_state` on every title.
- A title page names the country its streaming services are for, credits
  JustWatch for that data, and links genres, keywords, the original language,
  studios, networks, and streaming services to the matching browse page.
  Title details gain `genre_refs`, `keyword_refs`, and `watch_region`.
- `BLOOM_METADATA_REGION` sets the country for streaming services,
  certifications, and release dates. The default stays `US`.
- Long title lists load the next page as their end comes near, never repeat a
  title, and return to the same place after opening one. Metadata cursors now
  reach page 500, the last page TMDB serves, instead of page 20.
- Every title shows whether the library holds it, holds part of it, or has it
  on its way, whoever asked. The request form offers only what is missing,
  marks complete seasons, selects all missing seasons at once, and shows the
  remaining quota. The server refuses the rest with `title_already_available`.
  "Request missing films" on a collection leaves out films the library holds or
  anyone asked for. A profile marked `separate_copy`, such as 4K, can still be requested.
  Migration 00034 adds the columns and the episode table this needs.
- Requesters cancel their own pending requests, and approvers cancel pending
  requests, close approved ones that will never arrive, and delete finished
  records. New routes: `POST /api/v1/requests/{id}/close`,
  `POST /api/v1/requests/{id}/cancel`, `DELETE /api/v1/requests/{id}`,
  `GET /api/v1/requests/requesters`, and `GET /api/v1/requests/quota`.
- My requests is a page of its own. Request lists show posters and live
  download progress and can be filtered by kind and requester and sorted by
  age.
- Titles and items the library holds link to the media server's web client. An
  optional public address per server,
  `PUT /api/v1/media-servers/{id}/public-url`, is what people without
  `admin.settings` are sent to.
- Activity can be downloaded as CSV with the filters in force.
  `GET /api/v1/exports/activity` streams up to 100,000 watches and marks values
  that a spreadsheet could run as a formula.
- An account with `admin.settings` can delete wrong history rows, one from its
  watch page or several from Activity. Statistics and catalog totals follow at
  once, each row is audited, and a later import does not bring it back.
  Deleting an episode corrects its season and series too.
  `POST /api/v1/playback/watches/delete` is new. Migration 00035 adds the
  `deleted_watches` table that remembers what was removed.
- Statistics cover a custom range of days or all time as well as the rolling
  windows. Long windows are charted by week or month. A switch turns the charts
  over time, by weekday, and by hour from plays to watch time. New are the
  reasons streams are transcoded, the most streams at once per day, and the
  most played music. The statistics routes accept `from` with `to`, or
  `range=all`; windows report their `bucket`; `GET /api/v1/stats/concurrency` and
  `kind=music` are new; overview and per-user reports add `transcode_reasons`;
  and weekday and hour buckets add `watch_seconds`.
- An account with `admin.settings` can stop a stream or show a message on its
  device from a playing-now card. `POST /api/v1/playback/watches/{id}/stop` and
  `POST /api/v1/playback/watches/{id}/message` read the live session again
  first, answer `409 session_ended` or `409 session_not_controllable` when
  nothing can be done, and write an audit event without the message text.
  Media-server capabilities add `control_sessions`.
- Playing-now cards show the resolution, how far along the stream is, and when
  it is expected to end. A fold on each card holds the codecs, bitrate, audio
  channels, and the reasons for a transcode. A line above the cards adds up
  streams, transcodes, and bandwidth.
- Statistics has a page with everyone who watched something in the window:
  plays, watch time, last watch, last client, and last title, sortable by each
  column. `GET /api/v1/stats/users` returns up to 500 people instead of 50 and
  adds `media_server_name`, `last_client`, `last_item_id`, `last_item_name`,
  and `last_series_name`.
- The Activity page filters by person, library, client, device, type,
  transcode reason, and import source as well as before. Filters in force
  show as removable chips and live in the address. A person, library, client,
  or transcode reason in a history row narrows the list to it, and a person's
  statistics and each library card link to their full history.
  `GET /api/v1/activity` accepts `transcode_reason`. Transcode reasons read as
  words instead of the media server's codes.
- A People page, the first tab under Users, lists every user on every
  registered media server for accounts with `users.manage`: state, last
  visit, library access, and the linked Bloom account, with a search and a
  server filter. A server that does not answer says so in place while the
  others keep their people. New routes: `GET /api/v1/people/servers` and,
  beneath one server, `/libraries` and `/users`. Media-server capabilities
  gain `manage_users`.
- Each person has a page to disable and enable them, choose their libraries,
  allow downloads and Live TV, limit signed-in devices and remote bitrate, and
  delete them after typing their name. Bloom refuses every change to a
  media-server administrator, and every change is audited. New routes: `PATCH`
  and `DELETE /api/v1/people/servers/{media_server_id}/users/{media_user_id}`,
  with the error codes `media_user_administrator`, `media_user_unsupported`,
  and `media_user_libraries_blocked`. Changes to one user are serialized across
  replicas through `media_user_locks`, which migration 00036 adds.
- A person's access can end on a date, after which Bloom disables or deletes
  their user. A worker checks every minute, retries for as long as the media
  server is down, runs safely on several replicas, and leaves a user who has
  become an administrator alone. New routes: `PUT` and
  `DELETE .../users/{media_user_id}/expiry`. Migration 00036 adds
  `media_user_expiries`, and `bloom_media_user_expiries_total{action,outcome}`
  counts how due dates end.
- An invite can name the libraries, permissions, device and bitrate limits,
  and number of days of access a new user gets, and can expire on a chosen
  date. The limits are applied with the library access in one step before the
  signup succeeds, and again by the worker that finishes an interrupted
  signup. Duplicate starts a new invite from an existing one, and a new link
  comes with a QR code. Upgrade every replica before creating an invite with
  limits or a duration, and revoke such invites before a rollback: an older
  version ignores both and gives the new user neither. `POST /api/v1/invites` accepts
  `account_duration_days`, `allow_downloads`, `allow_live_tv`,
  `max_active_sessions`, and `remote_bitrate_limit`. New route:
  `GET /api/v1/invites/servers/{media_server_id}/libraries`, which needs only
  `users.invite`. Migration 00037 adds the invite columns.
- The invites page shows signups that stopped halfway, with what to do about
  each, to accounts with `admin.settings`, and only while there are any.
- An operator can create a one-time password reset link for a person. It works
  once within 24 hours, voids the earlier link, and opens a public page that
  sets a new password on the media server. Bloom stores only a digest of the
  code and never stores or logs the password. New routes:
  `POST .../users/{media_user_id}/password-reset` and `GET` and
  `POST /api/v1/password-reset/{code}`, rate limited like invite acceptance.
- The pages after an invite signup and after a password reset link to the media
  server's public address when one is set. `media_server_url` carries it in the
  signup answer and in the reset link's preview.
- Everyone's statistics and People link to each other, person by person, for
  accounts that may open both.
- Operators can create, change, and delete custom roles in the browser and choose
  permissions from plain descriptions. New routes: `POST /api/v1/roles` and `PUT`,
  `DELETE /api/v1/roles/{id}`. `GET /api/v1/auth/permissions` gains
  `description`.
- Operators can create local accounts, disable, enable, and delete accounts, assign
  roles, set an account's request quota, and link media users from an account's
  page. New routes: `POST /api/v1/accounts`, `PATCH` and `DELETE
  /api/v1/accounts/{id}`, and `PUT`, `DELETE
  /api/v1/accounts/{id}/roles/{role_id}`.
- My account, in the avatar menu, shows the signed-in account, changes its
  password, links media users, and ends its sessions. New routes under
  `/api/v1/me`: `account`, `password`, `sessions`, and `media-users`. They need the
  new permission `account.manage.own`. Migration 00038 gives it to every existing
  role in a way that replicas of the previous version ignore.
- People can sign in with their media-server account. An operator turns it on for
  each server and picks the role that new accounts get; it is off by default. New
  routes: `POST /api/v1/auth/media-servers/{id}/login` and `GET`, `PUT
  /api/v1/media-servers/{id}/sign-in`. `GET /api/v1/auth/providers` lists the
  servers that offer sign-in and is no longer cached for an hour. Migration 00038
  adds nullable or defaulted columns to `media_servers`, `account_media_users`,
  `accounts`, and `sessions`.
- The page after an invite signup links to Bloom's sign-in when the media server
  allows it. `POST /api/v1/invite/{code}/accept` gains `sign_in_media_server_id`.
- Title pages show IMDb, Rotten Tomatoes critics, and Metacritic scores
  beside TMDB's. For a title the operator holds they come from Radarr's library
  entry and the media server's critics score; OMDb fills the rest when an
  administrator stores an OMDb API key under Settings, Request settings.
  Bloom checks the key with OMDb before storing it encrypted. New routes:
  `GET /api/v1/metadata/{movies,series}/{id}/ratings` and `GET`, `PUT`,
  `DELETE /api/v1/metadata/providers/omdb/key`. Migration 00031 lets
  `metadata_providers` hold the `omdb` key. Bloom calls
  `www.omdbapi.com` only while a key is stored and a score is still missing,
  and caches scores for 6 hours.
- A title page shows the full facts: the certification, runtime, and
  genres under the title; Watch trailer and Request actions; the tagline,
  key crew, and keywords; a facts card with the TMDB score, status, US
  release dates, revenue, budget, language, country, studios, streaming
  providers, and IMDb link; the cast; and Recommendations and Similar titles
  rows marked with the caller's request state. A series adds its creators,
  networks, season and episode counts, air dates, and next episode.
  `GET /api/v1/metadata/movies/{id}` and `/series/{id}` carry this in a new
  `details` object, from one TMDB call using `append_to_response`.
- `GET /api/v1/playback/watches/{id}`, guarded by `stats.read.all`, returns one
  visible open or finished watch and conceals excluded users and libraries as
  `404 not_found`.
- A My notifications page for every signed-in account: one switch per
  event kind, saved as a whole; and a Notify me control on each title page
  that asks to be told when the title becomes available.

- An Activity page for administrators with `stats.read.all`: every watch
  across servers and people, newest first, filtered by title, server,
  delivery, source, and day, with each person linked to their statistics.
- A timeline on each person's statistics page that folds repeat plays of a
  title within a chosen gap into one sitting.
- An Exclusions page per media server, reached from the media servers table,
  where an administrator with `admin.settings` chooses the people and
  libraries Bloom leaves out.

- An Accounts page for administrators with `users.manage`: every account
  searchable by username, with its roles and where each came from, how it
  signs in, and its linked media users; one account opens on its own page.
- Administrator account list and detail API routes with username search,
  keyset pagination, derived sign-in methods, role-assignment sources, linked
  media users, and secret-free responses on SQLite and PostgreSQL.
- Cross-user activity and grouped per-user timeline APIs, guarded by
  `stats.read.all`, with bounded filters, literal title search, stable keyset
  pagination, and SQLite/PostgreSQL index-plan coverage.
- Per-media-server user and library collection exclusions through `GET` and
  audited `PUT /api/v1/media-servers/{id}/exclusions` administrator routes.
  The collector, all four import sources, catalog synchronization, playback,
  statistics, catalog, activity, and timeline reads honor the settings without
  deleting existing rows.
- SQLite/PostgreSQL migration `00027_activity_exclusions` adds the exclusion
  settings table, the per-user timeline keyset index, and the import job's
  unresolved-library counter.
- Per-account notification preferences at
  `GET/PUT /api/v1/me/notification-preferences`, as a complete enabled/disabled
  event-kind matrix guarded by `notifications.manage.own`. Every event defaults
  on; accounts never see or select the operator-owned channels.
- Idempotent title-availability subscriptions at
  `/api/v1/titles/{provider}/{provider_id}/subscription`, bounded to 500 per
  account and guarded by `notifications.manage.own`. Fulfilment now addresses
  the requester and deduplicated followers, and title detail responses expose
  the caller's `subscribed` state. This release derives the new permission for
  every role that has `requests.read.own`; the stored grant ships one release
  later with the `recipient_account_id` `NOT NULL` contract migration.
- Durable `playback.session_started` notifications for newly collected
  watches, committed with the watch and deduplicated by a retained watch-ID
  emission marker across restarts and notification retention.
- SQLite/PostgreSQL migration `00028_notification_preferences` adds account
  routing preferences, event recipients, title subscriptions, playback source
  payloads, per-recipient outbox identity, and durable playback emission
  markers. This release is the expand step: `recipient_account_id` remains
  nullable, with separate partial unique indexes for legacy unaddressed rows
  and addressed rows. One release later, the contract step must make the column
  `NOT NULL`, drop the legacy partial index, and store the derived
  `notifications.manage.own` grants after older binaries are gone.
- The Imports page offers a backup of another statistics tool as a source:
  choose the server, upload the `.jsonl` file, and watch the
  job like any other import.
- A type-agnostic Jellyfin library catalog now syncs on a durable leased
  schedule or by an authenticated on-demand route. New read routes expose
  library coverage, item metadata and history, recently added items, genre
  totals, and stale items.
- The `jellyfin_userdata` history-import source enumerates every Jellyfin user,
  including users without Bloom accounts, and creates one idempotent synthetic
  watch from each user's per-item play state when no richer watch exists.
- Migration `00024_library_catalog` adds the catalog and sync tables, catalog
  genre table, keyset-listing indexes, nullable watch series identity, and
  per-user identity for user-data imports to SQLite and PostgreSQL.
  `BLOOM_LIBRARY_SYNC_INTERVAL` controls scheduled walks and defaults to one
  hour.
- Libraries pages under Administration: cards per library with what it
  holds and how much was watched, a library page with recently added
  items, everything in it sorted by name, date, plays, watch time, or
  last played, genre charts, and what nobody has played in 90 days, and an
  item page with artwork, facts, play summary, and who watched it. A
  "Sync now" button asks for a fresh walk of a server's libraries.
- Statistics-tool `.jsonl` backup imports through the existing resumable import job
  pipeline, including bounded two-pass lookup resolution, movie and episode
  mapping, unknown-item retention, idempotent reruns, and Playback Reporting
  cross-source deduplication. SQLite and PostgreSQL migration
  00025 adds the new provenance value.
- SQLite/PostgreSQL migration `00026_watch_import_origin` adds bounded upstream
  import provenance and its partial lookup index. It backfills the Playback
  Reporting row ID encoded in existing `plugin:` markers when the
  encoded ID is at most 128 bytes. Longer suffixes retain a null origin ID.
  The migration cannot recover those rows' original activity IDs,
  so their `import_record_id` values remain unchanged.
- The requests page becomes Discover: rows of posters for what is trending
  this week, popular movies and series, upcoming movies, and series on the
  air, each tile carrying your own request state and loading more on demand,
  above the search and your requests.
- Cursor-paged TMDB discovery routes for weekly trending titles, popular
  movies and series, upcoming movies, and on-the-air series, with each title's
  caller-specific request state, plus day-cached movie and series genre lists.
- The shared `MetadataTitle` and `MetadataSeries` API responses now require a
  `backdrop_path` field.
- Resumable Playback Reporting and Bloom history imports, streamed ZIP watch
  export, audited administrator import routes, worker metrics,
  `BLOOM_IMPORT_WORKER_INTERVAL`, and SQLite/PostgreSQL migrations
  `00022_history_imports` and `00023_import_uploads`.
- An Imports page under Administration: start a Playback Reporting import
  for a server or upload another Bloom's export file, watch each job's
  counters update while it runs, cancel a waiting or running job, and
  download watches as one ZIP archive.
- Registration pages say which way a media-server or download-manager probe
  failed: the address could not be reached, the API key was rejected, the API
  was not found at that address, or the answer did not look like the expected
  server.
- `GET /api/v1/media-servers/{id}/users`, guarded by `admin.settings`, lists
  bounded media-server user identities for linking Bloom accounts.
- Administrators can link their own account to a media-server user from the
  My statistics page when nothing is linked yet, choosing the server and the
  user from lists.
- A registered-server item image proxy at
  `GET /api/v1/media-servers/{id}/items/{item_id}/image`, available to signed-in
  accounts with statistics or own-request read access. It bounds dimensions
  and response size, restricts image types, supports private caching and ETags,
  and never exposes media-server credentials.
- Nullable item runtime on playback-now, playback-history, and per-user
  statistics watches, updated when Jellyfin reports a runtime change without
  duplicating it in position samples.
- Distinct `unique_users` counts on title statistics and
  `order=plays|unique_users` on `GET /api/v1/stats/titles`, with the selected
  order isolated in statistics cache keys.
- SQLite/PostgreSQL migration `00020_watch_runtime` adds nullable, bounded
  `runtime_ms` storage to watches.
- Stream details on playback watches and bounded position samples, including
  containers, codecs, bitrate, dimensions, framerate, audio channels,
  direct-stream flags, and transcode reasons. Mid-play method and stream
  changes create new samples. Direct-play details follow the selected audio
  track, and framerates are rounded to hundredths.
- `GET /api/v1/playback/watches/{id}/positions`, guarded by `stats.read.all`,
  returns up to 512 position, play-method, and stream samples, retaining
  transitions ahead of position-only updates.
- SQLite/PostgreSQL migration `00019_stream_details` adds the queryable stream
  columns to watches and watch-position samples, plus the transition-retention
  marker on position samples.
- The playback tables show what each watch is streaming (resolution, codecs,
  bitrate) and link to the watch's sample series, where a mid-play change
  from direct play to a transcode appears as its own row with the reasons.
- `GET /api/v1/invites/servers`, guarded by `users.invite`, returns only
  cursor-paged media-server identifiers and names for invite creation (#39).
- Durable leased invite provisioning reconciliation with capped backoff and
  eight attempts, administrator list and audited dismissal endpoints,
  `BLOOM_INVITE_RECONCILE_INTERVAL`, backlog and outcome metrics, and
  SQLite/PostgreSQL migration `00018_invite_provisioning_reconciliation` (#41).

- Account-to-media-user links populated by signed-in invite acceptance, exact
  username matching, or administrator assignment.
- `GET /api/v1/stats/me` and `GET /api/v1/me/media-users` for accounts with
  `stats.read.own`.
- Administrator account-link routes at
  `/api/v1/accounts/{id}/media-users` and
  `/api/v1/accounts/{id}/media-users/{media_server_id}`.
- SQLite/PostgreSQL migration `00017_account_media_users`.
- A "My statistics" page for accounts with `stats.read.own`: the dashboard of
  the media-server user linked to the account, one per linked server, with a
  plain explanation when no user is linked yet.
- Playback watches now retain their Jellyfin collection-folder library. A
  bounded per-server cache and a 25-item post-poll backfill trickle resolve
  older watches without a separate scheduler.
- `GET /api/v1/stats/libraries` returns ranked library statistics, including an
  unknown-library row for unresolved watches.
- Every statistics report accepts a `library_id` filter when
  `media_server_id` is also supplied.
- SQLite/PostgreSQL migration `00016_watch_libraries` adds watch library
  identity and the server-library-start index used by filtered reports.
- The request queue shows who asked by username instead of a truncated
  account id.
- The Statistics page ranks libraries by plays, groups watches recorded
  before their library was known under one unknown row, and filters every
  report by one library.
- Webhook, Discord, and SMTP notification channels with encrypted credentials,
  request-event subscriptions, validated templates, probe-before-save and test
  sends, request events committed in the request transaction, idempotent
  fan-out, at-least-once leased delivery with the delivery id as a receiver
  deduplication key, bounded retries with transient-failure classification,
  lease-safe disabling and tombstone deletion, degraded-channel state, delivery
  metrics and history, and SQLite/PostgreSQL migration `00015`.
- Notification retention and worker interval settings:
  `BLOOM_NOTIFY_RETENTION` and `BLOOM_NOTIFY_WORKER_INTERVAL`.
- A Notifications page for accounts with `admin.settings`: register webhook,
  Discord, and email channels, pick the request events each receives, keep
  stored secrets by leaving the fields blank on edit, send a test message,
  and read each channel's delivery log with attempts and the last error.

- A Statistics page for accounts with `stats.read.all`: totals, most-watched
  movies and series, most active people, client, device, and play-method
  breakdowns, plays and watch time per day, and plays by weekday and hour in
  the viewer's own time zone, over the last 7, 30, 90, or 365 days and
  optionally one server; each person links to their own dashboard with
  their latest watches.
- Chart primitives for the web UI: bar and line charts drawn in SVG from the
  design tokens, each with its numbers available as a table.
- Statistics dashboard APIs for overview totals and rankings, daily and local
  time-pattern charts, title and user rankings, and per-user drill-downs. All
  reports use bounded portable queries on SQLite and PostgreSQL, support a
  1-365 day window, optional media-server filtering, IANA time zones, and the
  `stats.read.all` permission.
- SQLite/PostgreSQL migration `00014_stats_started_index`, statistics query
  duration metrics, and the bounded result-cache setting
  `BLOOM_STATS_CACHE_TTL` (default `30s`, `0` disables caching).

- Administrators register Radarr and Sonarr instances from the web UI and
  build request profiles from what an instance offers: its quality profiles,
  root folders, and tags. The request queue shows why a request failed and
  lets an approver send it again, and a processing request's queue progress
  is readable on demand from the queue and from "My requests".
- The Roles page shows and edits each role's request quota: how many movies
  and seasons its members may request in a rolling period, or no limit.
- Radarr and Sonarr registration with probe-before-save encrypted API keys,
  instance options, profile validation, idempotent approved-request dispatch,
  bounded retries, live queue progress, configurable availability polling,
  lifecycle audit/domain events, and SQLite/PostgreSQL migration `00013` with
  immutable dispatch snapshots, expiring lease state, and availability-check
  scheduling state. PostgreSQL manager-name ordering uses binary collation to
  match SQLite.
- Request fulfilment settings `BLOOM_REQUEST_AVAILABILITY_SOURCE` and
  `BLOOM_REQUEST_AVAILABILITY_INTERVAL`.
- Anyone allowed to request media can search The Movie Database from the web
  UI, browse results as a poster grid, open a movie or series, pick seasons
  and a request profile, and follow their own requests. Posters load from
  TMDB's image host, the one third-party origin the page's content security
  policy allows for images.
- Administrators can prepare requests from the web UI: store or remove the
  TMDB API key (its presence is shown, the key never is), manage request
  profiles that name the download manager, quality profile, root folder, and
  tags an approved request is sent to, and approve or decline pending requests
  with an optional reason from a queue filtered by status.
- Runtime restart coverage on SQLite and PostgreSQL proves that database-backed
  browser sessions survive process replacement and logout revocations remain
  effective.
- SQLite and PostgreSQL migration `00012` for encrypted metadata-provider
  credentials, request profiles and tags, media requests and seasons, and role
  and account rolling request quotas.
- TMDB movie and series search and detail routes, encrypted TMDB key settings,
  request-profile administration, request create/list/detail/approve/decline,
  and role and account quota routes with OpenAPI contracts, audit events,
  metrics, bounded caching, rate limiting, and transient-only retries.
- Request authorization using `requests.create`, `requests.read.own`, and
  `requests.approve`; `admin.settings` protects provider credentials, profiles,
  and account quota overrides, while `admin.roles` protects role quotas.
- Invites in the web UI: `/admin/invites` (guarded by `users.invite`) creates
  an invite for a registered media server with an expiry and a use limit,
  shows the link once, lists invites with their status, and revokes them; the
  public `/invite/<code>` page lets the invited person choose a username and
  password and creates their account on the media server.
- Adaptive per-server Jellyfin playback collection from `GET /Sessions`, with
  persisted pause/resume segments, bounded position samples, missed-poll stop
  detection, restart recovery, and bounded failure backoff.
- SQLite/PostgreSQL migration `00011_playback_collection` for watches, watch
  segments, and watch positions, with source attribution on every row. Deleting
  a media server stops its collector before cascading its playback data.
- Administrator playback APIs `GET /api/v1/playback/now` and cursor-paged
  `GET /api/v1/playback/history`, guarded by `stats.read.all` and returning the
  watch source.
- Playback settings `BLOOM_PLAYBACK_POLL_ACTIVE`,
  `BLOOM_PLAYBACK_POLL_IDLE`, `BLOOM_PLAYBACK_MISSED_POLLS`, and
  `BLOOM_PLAYBACK_RESUME_WINDOW`, plus poll, latency, open-watch, and closure
  metrics.
- Playback page in the administration area (`/admin/playback`, guarded by
  `stats.read.all`): what is playing now on every media server, refreshed
  every ten seconds, and the recent finished watches with their watch time,
  paged and filterable by server.
- **Settings → Indexers** shows the set of site definitions, changes where it comes from, and takes a
  `.zip` archive.
- Media servers page in the administration area (`/admin/media-servers`,
  guarded by `admin.settings`): register a Jellyfin server with its API key,
  see the capabilities Bloom detected, and remove it.
- Invite storage on SQLite and PostgreSQL through migration `00010`, including
  library selections and redemption records while retaining only code hashes.
- Administrative invite create, list, get, and revoke routes guarded by
  `users.invite`, plus public preview and acceptance routes with rate limits,
  CSRF protection, audit events, metrics, and compensating Jellyfin user
  deletion when library access cannot be applied.
- Automatic first-administrator startup bootstrap with the `admin` username,
  the built-in `owner` role, and the optional `BLOOM_BOOTSTRAP_USERNAME`
  override. Existing accounts are never changed, and concurrent startup
  attempts converge on one account.
- Administration area in the web UI: an `Admin` entry for accounts holding an
  admin permission, and a roles page that lists every role with its kind and
  permissions, paged through the roles API.
- Jellyfin media-server registration, encrypted API-key storage, connection
  probes, capability reporting, library listing, `admin.settings` route guards,
  audit events, outbound metrics, and SQLite/PostgreSQL migration `00007`.
- Pinned Jellyfin 12.1.0 OpenAPI input and scoped `oapi-codegen` output for the
  system-information and virtual-folder operations, with `make generate` and a
  stale-generation verification gate.
- Generic OIDC sign-in with provider discovery, authorization-code exchange,
  PKCE, verified issuer/subject identities, role-claim mapping, bounded
  dependency retries and telemetry, `GET /api/v1/auth/providers`,
  `POST /api/v1/auth/oidc/start`, and `GET /api/v1/auth/oidc/callback`.
- `BLOOM_PUBLIC_URL` and OIDC settings `BLOOM_OIDC_ENABLED`,
  `BLOOM_OIDC_DISPLAY_NAME`, `BLOOM_OIDC_ISSUER_URL`, `BLOOM_OIDC_CLIENT_ID`,
  `BLOOM_OIDC_CLIENT_SECRET`, `BLOOM_OIDC_REDIRECT_URL`, `BLOOM_OIDC_SCOPES`,
  `BLOOM_OIDC_USERNAME_CLAIM`, `BLOOM_OIDC_ROLE_CLAIM`,
  `BLOOM_OIDC_ROLE_MAP`, `BLOOM_OIDC_DEFAULT_ROLE`,
  `BLOOM_OIDC_ALLOW_INSECURE_ISSUER`, `BLOOM_OIDC_DISCOVERY_TIMEOUT`,
  `BLOOM_OIDC_TOKEN_EXCHANGE_TIMEOUT`, and `BLOOM_OIDC_JWKS_FETCH_TIMEOUT`.
- Migration `00008_oidc_identities` adds issuer-and-subject-keyed OIDC links.
  Migration `00009_account_role_sources` records `manual` or `oidc` role-grant
  provenance. Apply both before rollout. Their down migrations restore the
  prior schema; rolling back `00009` preserves the effective assignment but
  collapses overlapping source provenance.
- Main-branch and tagged-release image publishing with candidate-first smoke
  tests, source- and signer-bound attestation plus SBOM verification for
  immutable-image reuse, required CI and PostgreSQL gates, pre-promotion
  provenance, ancestry-guarded `main` and version-guarded stable aliases,
  deterministic bounded seven-day cleanup of unpromoted candidates,
  anonymous-pull validation, and an SBOM.
- Bootstrap of the service: Go HTTP server with `/livez`, `/readyz`, `/metrics`,
  and `GET /api/v1/version`; embedded React UI; SQLite (default) and PostgreSQL
  storage at parity; container image and CI.
- Repository hygiene: Dependabot, pull request template, code owners, security
  policy, and this changelog.
- Local authentication with `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`,
  and `GET /api/v1/auth/me`; server-side `bloom_session` cookies; and the
  `create-admin` recovery command.
- Permission-based authorization with a stable public catalog at
  `GET /api/v1/auth/permissions`, effective roles and permissions in
  `GET /api/v1/auth/me`, guarded role listing at `GET /api/v1/roles`, denial
  audit events, and per-permission denial metrics.
- Migration `00006_roles` for roles, role permissions, and account-role
  assignments on SQLite and PostgreSQL. It seeds immutable built-in `owner`
  and `member` roles and leaves existing accounts role-less with an operator
  notice instead of guessing assignments. `create-admin` now assigns `owner`
  atomically and audits the assignment.
- The `grant-role --username <name> --role <role>` recovery command assigns a
  role to an existing role-less account. Repeating an existing assignment
  succeeds without duplication. Unknown accounts, unknown roles, and storage
  failures return an error; audit-sink failures are logged without masking the
  assignment result.
- Migration `00002_local_auth_sessions` for local Argon2id credentials,
  account-disable state, and database-backed sessions on SQLite and PostgreSQL.
- Migrations `00003_canonical_usernames`, Go migration `00004`, and
  `00005_require_canonical_usernames` stage the nullable schema expansion,
  PRECIS UsernameCaseMapped backfill, and exact `NOT NULL` uniqueness contract
  on SQLite and PostgreSQL. Key collisions leave version and account data
  unchanged. Rolling back all three restores the original display usernames.
- Authentication settings `BLOOM_SESSION_COOKIE_SECURE`,
  `BLOOM_SESSION_LIFETIME`, `BLOOM_SESSION_IDLE_TIMEOUT`,
  `BLOOM_LOGIN_RATE_REFILL_INTERVAL`, `BLOOM_LOGIN_RATE_BURST`, and
  `BLOOM_LOGIN_RATE_MAX_KEYS`, plus `BLOOM_LOGIN_MAX_CONCURRENT` for bounded
  Argon2id admission.
- `BLOOM_BOOTSTRAP_PASSWORD` as automatic first-administrator input and as
  non-interactive secret input for the `create-admin` recovery command, plus
  `BLOOM_TRUSTED_PROXY_CIDRS` as an off-by-default forwarded-client-address
  allowlist.
- A shared new-password policy for automatic bootstrap and `create-admin`: 15
  through 1024 Unicode characters, subject to the existing 4096-byte input
  bound and an embedded offline common-password denylist, with no
  character-composition rules.

### Removed

- `BLOOM_DATA_DIR` and filesystem upload staging are removed. Bloom no longer
  needs a data directory for imports.
- The image workflow no longer opens deployment pull requests or needs a
  deployment token; it publishes and promotes images only.

### Changed

- Database reads use explicit column projections so additive schema changes remain compatible with older binaries during rolling deployments (#93).
- Statistics-backup imports now keep each activity's own ID in `import_record_id` and
  store an imported Playback Reporting row ID separately in
  `import_origin_record_id`. Cross-source deduplication and concurrent
  PostgreSQL import locking use the separate origin ID, so a native
  activity ID beginning with `plugin:` is no longer rewritten.
- A watch's details page reads as a timeline (started, paused, resumed,
  seeked, delivery changes, last seen) instead of every polled sample; the
  raw samples sit behind a disclosure.
- Discover and search say why TMDB could not be used when the API reports a
  reason (unreachable, rejected token, unusable answer, not answering) and
  say so when Bloom itself took too long to answer.
- The Imports page offers the export as one zip download and accepts that
  zip, or an older JSON Lines export, for a Bloom export import.
- Title pages open with a hero: the backdrop behind the poster, name, and
  overview, with the request form below. Discover shows the search form only
  with results; searching starts from the top bar.
- Catalog item, descendant-history, and stale-item routes now use bounded
  keyset cursors instead of offsets. Cursors are bound to the route, filters,
  sort, and fixed time window, and mismatched reuse returns `422`. Date ordering
  is explicit for unknown and never-played items, and genre totals are
  aggregated in SQL.
- Catalog lease recovery preserves shutdown checkpoints, replays an interrupted
  library from its first page, and only archives after every library completes
  under one generation. Before archival, Bloom revalidates missing identifiers
  against Jellyfin in bounded batches, so changing page composition cannot
  archive an item that still exists.
- Catalog item sorts now use filtered or unfiltered indexes and maintained
  per-item playback rollups. Collectors and importers refresh affected rollups,
  and successful catalog completion rebuilds them.
- Rich history imports supersede an existing Jellyfin user-data synthetic watch
  for the same user and item regardless of commit order.
- The app shell is reworked: a sidebar with icons and an Administration
  section that links straight to each admin page, a top bar with a global
  title search and the session controls, a drawer on small screens, and a
  darker palette closer to the apps Bloom replaces.
- Playback and statistics pages show artwork through the item image proxy:
  playing-now sessions are cards with the poster, who is watching, where,
  and a progress bar against the item's runtime; most-watched titles are
  ranked poster tiles; the statistics page adds most-popular rows ranked by
  how many different people watched; most active people and libraries are
  cards instead of bar charts.
- Watch exports are one streamed ZIP download containing a manifest, every
  watch, import-job provenance, and a trailing summary with record counts and
  entry byte sizes. Bloom export imports accept that compressed ZIP only.
- Import uploads now stream into fixed-size database chunks. Terminal job
  transitions delete linked chunks in the same transaction, and worker scans
  delete bounded batches of expired orphan uploads.
- Bloom export imports now retain the complete exported watch snapshot except
  segments and position samples. Collected watches win import deduplication in
  either commit order, including runtime, and every malformed Playback Reporting
  field after a valid ascending row ID is skipped with cursor progress.
- Large import uploads and streamed watch exports use the bounded
  `BLOOM_IMPORT_TRANSFER_TIMEOUT` deadline (`10m` by default, valid from `30s`
  through `2h`) instead of the global 15-second HTTP transfer deadlines.
- Import batches now fence every write and checkpoint with the active lease.
  Import persistence failures remain distinguishable from missing jobs and
  expired leases.
- Upstream probe failures now say whether the server was unreachable, rejected
  the credential, was not found, or answered unexpectedly.
- TMDB metadata authentication now accepts only the v4 API Read Access Token,
  sends it as a Bearer credential instead of a URL query parameter, and treats
  previously stored v3 API keys as not configured until they are replaced.
- The request settings page asks for TMDB's API Read Access Token and refuses
  a v3 API key before sending it.
- Invite code preview and acceptance now perform the same bounded database
  lookup and library-read sequence for malformed, non-canonical, unknown,
  expired, exhausted, and revoked codes, and verify the selected digest with a
  constant-time Go comparison (#40).
- Invite acceptance secrecy coverage now includes application logs, the audit
  stream, Prometheus output, and panic recovery; recovered panic payloads are
  no longer logged (#45).
- Invite provisioning now contains adapter panics inside the compensation path,
  records users found after ambiguous creation as unowned terminal failures for
  manual resolution, never deletes or changes policy for those users, bounds
  every reconciliation database operation, and rejects administrator dismissal
  with `invite_provisioning_failure_leased` while a worker lease is live.
- Invite provisioning failure transactions now report a durable row only after
  commit, retry uncertain outcomes idempotently with the original failure ID,
  and contain reconciliation provisioner panics as generic retry or terminal
  outcomes after releasing operation resources.
- The invites page lists servers through `GET /api/v1/invites/servers`, so an
  inviter without `admin.settings` can choose a server.

- OIDC configuration now bounds client identifiers, client secrets, scopes,
  claim names, role-map claim keys, and the public URL, and rejects malformed
  text before it reaches protocol or claim-lookup boundaries.
- OIDC issuer configuration now requires its exact canonical URL form and
  rejects queries, fragments, opaque URLs, and empty query or fragment
  delimiters.
- OIDC exchange failures now retain their wrapped cause and produce one
  bounded boundary log classification with sensitive provider detail redacted.
- Empty chunked requests to `POST /api/v1/auth/oidc/start` now behave like
  other requests with an omitted optional body.
- Media-request responses now include the requester's current display username
  without copying it into request storage; the field is empty if the account
  no longer exists.
- Fulfilment now snapshots each request's manager and dispatch options, polls
  processing requests fairly, uses expiring exclusive dispatch leases, treats
  only authoritative Radarr or complete per-season Sonarr file state as
  availability, and moves structurally malformed availability responses to
  `failed`.
  Existing Radarr movies are reconciled and searched, while existing Sonarr
  monitored seasons are preserved and only newly requested seasons are searched.
- Download-manager option responses now encode empty quality-profile,
  root-folder, and tag collections as `[]` instead of `null`.
- The web UI has a design system: a dark-first palette with a light scheme
  when the system asks for it, an app shell with a sidebar that becomes a
  sticky top bar on narrow screens, and shared cards, forms, buttons, badges,
  and tables. Every page uses it; tables scroll inside their cards.
- `BLOOM_SECRET_KEY` is read from the environment only and the `-secret-key`
  flag is removed, so usage output and process arguments can never carry a
  secret. `BLOOM_OIDC_CLIENT_SECRET` follows the same rule.
- `create-admin` is now the recovery path for administrator access. Normal
  first-run setup starts Bloom with `BLOOM_BOOTSTRAP_PASSWORD`, signs in, and
  then removes the variable from the service environment.
- Successful login responses now include the account's sorted role names and
  effective permissions, matching `GET /api/v1/auth/me`.
- Invite acceptance now rejects invalid, expired, deleted-account, and
  disabled-account session cookies instead of treating them as anonymous.
- Administrator link deletion now records a durable suppression that blocks
  automatic username rematching. Administrator `PUT` clears the suppression,
  and account-link lists expose suppressed rows only with
  `include_suppressed=true`.

### Fixed

- Failed TMDB credential probes keep the submitted Read Access Token out of
  client errors, application logs, and audit events.
- TMDB discovery and genre lists reject malformed or oversized provider data,
  and unexpected list-endpoint 404s now return the documented unavailable
  provider failure instead of an undocumented client 404.
- TMDB retries are limited to 429, 502, 503, and 504 while every upstream 5xx
  remains classified as unavailable. The API contract now restricts failure
  reasons to the combinations emitted by each provider boundary.
- TMDB operations now have a six-second total deadline across retries. Metadata
  failures include an actionable `reason`, and repeated provider warnings are
  limited to once per minute for each reason.
- Playback startup now remains available when the initial media-server listing
  fails, reports the failure once, and retries during the bounded refresh loop.
- SQLite database startup now supplies the foreign-key pragma when the
  configured DSN omits it. Explicitly disabled foreign keys still fail
  startup, and shipped container DSNs now declare the enabled pragma.
- Media-server credentials are bound to registration metadata and carry a
  derived key id. HTTPS is the default, plaintext HTTP requires a persisted and
  audited override, unsafe special-purpose destinations are denied at validation
  and dial time, environment proxies are bypassed, retries are transient-only,
  and every media-server handler and dependency call has a bounded budget.

- Image publishing skips the artifact attestation steps, with a notice, when
  attestations are unavailable for the repository's plan, and keeps every other
  proof step; a public repository gets signed provenance automatically.
- Authentication hardening now isolates session middleware from SPA assets,
  bounds password and account-store work, parses complete trusted-proxy chains,
  prevents stale session resurrection, and keeps expired-session cleanup ahead
  of creation throughput with failure telemetry.
- Login rate-limit admission now rejects from existing exhausted buckets before
  allocating new keys, uses bounded expiry bookkeeping, and reports the earliest
  capacity availability. Session expiry and cleanup use the injected clock, and
  cleanup failures log their wrapped cause once per failure streak.
- CI now builds and scans with the same Go toolchain as local and container
  builds (`toolchain go1.27.1` in go.mod).
