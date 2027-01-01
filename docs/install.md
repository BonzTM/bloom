# Install

The [quick start](../README.md#quick-start) runs Bloom with SQLite. This page covers
the rest.

## The image

`ghcr.io/bonztm/bloom` is an amd64 image. It listens on port 8080, runs as a
non-root user, and needs no writable path except the SQLite folder.

| Tag | Use it to |
|---|---|
| `main` | follow the latest change that passed every check |
| `main-<commit>` | pin one exact build; this tag never moves |

The database holds sessions, settings, and uploads. With PostgreSQL, the container
stores nothing on disk.

### The data folder

With SQLite, the database is `/data/bloom.db`. The user of the container must be able
to write to that folder. Otherwise, startup fails with `unable to open database file`.

- **A folder on your machine:** set `user:` to the owner of the folder, as the quick
  start does.
- **A new Docker named volume:** leave `user:` out. A volume from an earlier image can
  still belong to root. Remove it if it is empty.

## Put Bloom behind HTTPS

Bloom speaks plain HTTP. Put a reverse proxy with TLS in front of it for every address
except `localhost`. Then set:

```bash
BLOOM_PUBLIC_URL=https://bloom.example.com
BLOOM_TRUSTED_PROXY_CIDRS=172.18.0.0/16    # the addresses of your proxy
```

`BLOOM_TRUSTED_PROXY_CIDRS` lets Bloom read the visitor's address from
`X-Forwarded-For`. Without it, all visitors share the sign-in limit of the proxy's
address.

WARNING: `BLOOM_SESSION_COOKIE_SECURE=false` makes sign-in work over plain HTTP. It
also lets anyone on the network copy the session. Use it only for local development.

## Use PostgreSQL

SQLite and PostgreSQL have the same features. Choose PostgreSQL when you already run
it, or when you want more than one replica.

```bash
BLOOM_DB_DRIVER=postgres
BLOOM_DB_DSN='postgres://bloom:password@db.example.com:5432/bloom?sslmode=require'
```

To move watch history between the two, use
[export and import](statistics.md#export-history).

## Apply migrations

Bloom needs its database schema before it serves requests.

- **One container:** set `BLOOM_DB_MIGRATE_ON_STARTUP=true`.
- **Several replicas:** run the image once with the `-migrate` argument, wait for it to
  end, and then start the new version. In Kubernetes, use a Job.

## Create the first administrator

Set `BLOOM_BOOTSTRAP_PASSWORD` before the first start. Bloom creates the account
`admin` with the `owner` role when no account exists. `BLOOM_BOOTSTRAP_USERNAME`
changes the name. Remove the password from the environment after you sign in. Bloom
never uses it to change an account that exists.

Usernames have 3 to 64 letters, digits, `.`, `_`, or `-`. They cannot start or end with
one of these separators. Passwords have 15 to 1024 characters. Bloom refuses common
passwords and has no rules about symbols or capitals.

### Recover access

When no administrator can sign in, create another one:

```bash
docker compose run --rm bloom create-admin --username recovery-admin
```

Bloom asks for the password, unless `BLOOM_BOOTSTRAP_PASSWORD` is set. Then it uses that
value without asking, so remove an old one from `.env` first. To give an existing account a role, run
`grant-role --username <name> --role owner` in the same way.

## Reach other services

| Address | Bloom calls it for |
|---|---|
| your media servers, Radarr, Sonarr | everything that involves them |
| `api.themoviedb.org` | search, discovery, and title details |
| `www.omdbapi.com` | extra scores, only with an OMDb key |
| your notification services | Discord, email, and webhooks |
| your identity provider | single sign-on |

Browsers load posters from `image.tmdb.org`.

Private network addresses work. Bloom refuses loopback, link-local, multicast, and
cloud metadata addresses, so `localhost` cannot be a media server. Bloom does not use
`HTTP_PROXY` for a media server.

Use HTTPS for media servers and download managers. Each form has a choice to allow
plain HTTP. It sends an administrator key over the network without encryption, so use
it only on a network that you trust.

### The address that people use

Bloom may reach Jellyfin at an internal address. Set the address for people under
**Settings → Media servers → Public address**. Titles in the library then link to
Jellyfin, and invites and password resets show the address. Without it, only people with
`admin.settings` see the link.

### See whether connections work

Bloom checks each media server and download manager about every 30 seconds, with one call
that needs the API key. **Settings → Media servers** and **Settings → Download managers**
show the state of each one. The home page lists those that do not work, for accounts with
`admin.settings`. Scripts can read `GET /api/v1/connections`.

- A connection fails after two failed checks in a row, so one slow answer does not count.
  A service that stops shows within about 70 seconds.
- The time that Bloom shows is the first failed check. A restart of Bloom keeps it.
- After one answer, the connection works again.
- A failed connection does not change `/readyz`, and everything that does not need it goes on.
  A connection that fails, or works again, gets one line in the log, at most once for each
  running Bloom.
- When Bloom itself cannot make the check, for example because it cannot read the stored
  key, this does not count as a failure. After 2 minutes without a result, the connection is
  unchecked. The log then has `connection could not be checked`.

Bloom does not check notification channels, because that would send a message. It does not
check TMDB and OMDb either.

### Remove a media server

WARNING: This deletes the watch history, library catalog, and account links of that
server. [Export the history](statistics.md#export-history) first.

Bloom refuses to delete a server that ever had an invite, also when the invite was used,
revoked, or has expired. The page says so, and nothing is deleted. To stop new signups,
[revoke the invites](people.md#invite-someone) of that server.

## Back up

Back up two things together:

1. The database.
2. `BLOOM_SECRET_KEY`.

The key encrypts every stored credential. Keep it the same across restarts, replicas,
restores, and upgrades. There is no command to change it.

### If the key is lost

Search every backup for the key first. Without it, Bloom cannot use any stored
credential.

WARNING: Do not delete a media server to register it again. That deletes its watch
history. Bloom also refuses to delete a server that ever had an invite.

When the key is gone for good, start again and keep the history:

1. [Export the history](statistics.md#export-history), once for each media server.
2. Start Bloom with a new database and a new key.
3. Register each server again, and import the export for it.

Accounts, invites, requests, and settings do not move.

## Watch the service

| Path | Purpose |
|---|---|
| `/livez` | the process runs |
| `/readyz` | the database answers; `503` when it does not |
| `/metrics` | Prometheus metrics |

Logs go to standard output as JSON. Security events go to standard error, so that you
can keep them apart. Set `BLOOM_OTLP_ENDPOINT` to export traces.

Do not expose `/metrics` to the internet. It has no sign-in.
