# Requirements

What Bloom must do, and what it leaves out. The owner set the scope on 2026-09-21 and
widened it on 2026-12-31. The [decisions](../decisions/) record how. The
[changelog](../CHANGELOG.md) records what exists.

## Goal

One self-hosted service gives a Jellyfin operator invites and user management, playback
statistics, and media discovery and requests. It also finds, gets, and organizes the media
of every kind. It has one binary, one API, and one web app.

Bloom manages and observes media servers through their APIs. It does not replace them. It
hands downloads to the download clients that the operator runs.

Bloom is made of modules. The module map in
[spec 0002](../specs/0002-modules-and-engines.md) is part of these requirements, and that spec
also has the order of the work. Each module gets its own spec before its code.

## What it must do

### People and invites

- Create, limit, expire, and revoke invite links. Tie each one to libraries and
  permissions.
- Create the user on the media server when someone accepts.
- List, edit, disable, and delete users, and end access on a date.
- Let people reset a password without an operator who knows it.
- Support sign-in with OpenID Connect from the first version.
- Show new people how to get started after signup.

### Statistics

- Show live sessions with user, device, client, and play method.
- Keep history for each person and title, with accurate watch time. Survive restarts.
- Report top titles, active people, library growth, clients, busy hours, and stale media.
- Import history from before Bloom. Export all of it.
- Let people see their own numbers without administrator access.
- Keep the load on an idle media server low.

### Discovery and requests

- Browse and search movies and series.
- Request movies and single seasons, with separate targets for versions such as 4K.
- Approve by hand or by permission, with quotas for each person and period.
- Track a request until the title is available.
- Tell people what happened to a request, through the services they use.

### Getting and organizing media

A part of this exists: a person searches the indexers, chooses a release, and sends it to a download client. The
rest is planned, and arrives one module at a time.

- Keep a list of wanted movies, series, music, books, audiobooks, comics, and games.
- Search indexers, choose a release by the operator's quality rules, and explain the choice.
- Hand the release to a download client, then import, rename, and organize the files.
- Search for better versions until a title meets its rules.
- Get subtitles, trailers, posters, and information files.
- Bring live TV channels, a guide, and recordings together.
- Remove unwatched or old titles by rule, with a preview, protection, and a delay.
- Find damaged files, and convert files without losing the original.
- Keep versions such as 4K, and kinds such as anime, in libraries with their own rules.
- Add media files that already exist, in place and with a preview.
- Show on one page why a title has not arrived.

## What it leaves out

- Playing, reading, or streaming media.
- A built-in download client. Bloom drives the clients that the operator runs.
- Podcasts, dashboards for other apps, and phone or TV apps.
- Plugins from outside in the first version.
- A metadata service that Bloom hosts for its users.
- Plex as a media server in the first version. The design must allow it later.
- Anything that neither this page nor the module map in
  [spec 0002](../specs/0002-modules-and-engines.md) lists. Add it there or here first.

## Rules for the design

- **Everything external is replaceable.** Each service sits behind an interface with one to
  three methods in `internal/core`, and tests use a hand-written stand-in.
- **Every area is a module.** Modules meet only through interfaces in `internal/core`
  ([ADR 0012](../decisions/0012-modules-in-one-binary.md)).
- **No media file is lost.** Bloom deletes one only by a rule that the operator turned on, or
  after a confirmation. A failed import deletes nothing.
- **SQLite by default, PostgreSQL with the same features.**
- **One repository and one image.**
- **One operator.** An installation can have several media servers.
- **Watch history is personal data.** So are usernames, email addresses, and IP addresses.

| Connection | Exists | Possible later |
|---|---|---|
| Media server | Jellyfin | Emby, Plex |
| Sign-in | password, Jellyfin, OpenID Connect | trusted proxy, LDAP |
| Metadata | TMDB, with scores from OMDb | TVDB, MusicBrainz, OpenLibrary, and sources for audiobooks, comics, and games |
| Download manager | Radarr, Sonarr | the engines that are part of Bloom |
| Indexers | Usenet and torrent indexers with an API, sites with a public definition, and 18 sites that Bloom knows by itself | more sites without a definition |
| Download client | SABnzbd, NZBGet, qBittorrent | others |
| Subtitles | none | subtitle sites |
| Notifications | Discord, email, webhook | Telegram, Pushover, Gotify, ntfy, Slack, Pushbullet, web push |
| Playback source | session polling | media-server websocket or webhooks |

## Lessons to keep

Research on comparable tools in September 2026 found the same problems again and again.

- Store every time in UTC, and keep each fact in one place.
- Never store a secret as plain text, and never ship a provider key in the source.
- Keep reports out of database-specific procedures, so that both databases stay equal.
- Do not poll every second, and do not let memory grow with history.
- Never build SQL from strings.
- Require sign-in on every route that is not public on purpose.
- Allow more than one media server, sign-in method, and download target at a time.

People asked most for single sign-on, music requests, hosting under a sub-path, custom
branding, removal requests, title subscriptions, requests for single episodes, a release
calendar, and API keys for each person.
