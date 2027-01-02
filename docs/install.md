# Install

The [quick start](../README.md#quick-start) runs Bloom with SQLite. This page covers
the rest.

## The image

`ghcr.io/bonztm/bloom` is an amd64 image. It listens on port 8080, runs as a
non-root user, and needs no writable path except the SQLite folder.

| Tag | Use it to |
|---|---|
| `main` | follow the latest change that passed every check |
| `main-<commit>` | pin one exact build; this tag never moves. Merges in quick succession share one image, so not every commit has one |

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
that needs the API key. It checks the [download clients](download-clients.md) too, while that module is on. **Settings → Media servers** and **Settings → Download managers**
show the state of each one. The home page lists those that do not work, for accounts with
`admin.settings`. Scripts can read `GET /api/v1/connections`. A failure of 10 minutes can
send [an alert](notifications.md#alerts).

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

Keep two things, in different places:

1. A backup file. It has every record of Bloom.
2. `BLOOM_SECRET_KEY`. It is not in the file.

The key encrypts every stored credential. Keep it the same across restarts, replicas,
restores, and upgrades. There is no command to change it.

WARNING: Anyone can read the names, email addresses, watch history, password hashes, and
sign-in sessions in the file. Only stored credentials are encrypted.

### Make a backup

For the quick start setup:

```bash
docker compose exec -T bloom /bloom backup > bloom-backup.zip && echo complete
```

Bloom can go on meanwhile. The file has every record of one moment. It is complete only when
the command ends with exit code 0. `-T` is necessary, because a terminal would change the file.

With the permission `admin.backup`, you can also download the same file under **Settings →
Backup**. Only the `owner` role has it at first. Each download is in the security events. When it
takes longer than `BLOOM_IMPORT_TRANSFER_TIMEOUT`, it ends, and the browser reports an error.

A script on another machine can download it with an [API key](api.md#sign-in):

1. Make a role with only `admin.backup` and `api_keys.manage.own`, and an account with this role.
2. Sign in as this account, create an API key, and put `X-Api-Key: <key>` into the file `bloom.key`.
3. Download the file. `curl` ends with an error when the file is not complete:

```bash
curl -fsS -H @bloom.key -o bloom-backup.zip https://bloom.example.com/api/v1/backup && echo complete
```

**WARNING: whoever has this key can download every record of everybody.** Keep it as safe as the
backup.

- The command needs the settings of the running Bloom, and no space on its disk.
- It refuses a `BLOOM_SECRET_KEY` that opens none of the stored credentials. When only some
  belong to another key, it makes the backup and warns.
- In PostgreSQL, a migration waits until the backup ends.
- It leaves out the sessions of Bloom at indexer sites. A backup that an older version makes after a step back can
  have them, encrypted. A restore leaves them out.

### Back up every day

Bloom can write one backup a day into a directory that you choose, and keep the newest 14.

1. Mount a volume or a folder of the host, for example at `/backups`. Use another disk than the one
   with the database. Its file system must be able to rename a file in one step, as the usual local
   ones do.
2. Let the user of the container write there. In the image, this is the user 65532:
   `sudo chown 65532:65532 /srv/bloom-backups`.
3. Set `BLOOM_BACKUP_DIR=/backups` for every process of Bloom, and start it again.
4. Look into the directory after a minute. It has the first file, such as
   `bloom-backup-2027-01-31T040000Z-<series>.zip`.

**Settings → Backup** shows the last good backup with its time and size, a backup that is under way,
and why the last one failed. It says so when the last good backup is older than two days.

- Bloom reads each file back before it gets its name. A name that begins with a dot and ends with
  `.partial` is a file that is not finished.
- Bloom deletes only files that are on its own list. It compares the name, the size, and the checksum
  at the end, so a file that you put in the place of one stays. It does not read old files again, and
  does not find one that the disk damaged later.
- When a file cannot be deleted, for example because the storage locks it, Bloom still makes each new
  backup, and tries the old file again after it. The page says how many files stay, and the log names them.
- The order of writing decides which 14 files stay, also after a change of the clock.
- When a backup fails, the log says why, and Bloom tries again after an hour. A notification channel
  can send [an alert](notifications.md#alerts). When the machine stops
  during a backup, the next try comes within about an hour.
- A backup has at most 50 minutes. When the volume stops answering, Bloom gives the backup up after that
  time and goes on with everything else. It begins no other one while the volume hangs.
- When the newest backup is not in the directory any more, Bloom writes nothing. The volume may not be
  mounted. Mount it again, and Bloom goes on within an hour. If you moved or deleted the files on purpose, select
  **Use this directory** under **Settings → Backup**. This counts for the next backup
  only, and only for what the page shows at that time.
- After a restore, Bloom begins a new series of files. It never deletes the ones from before the
  restore. Delete them yourself when you do not need them any more.

### Restore a backup

A backup of either kind of database fits into both, in the same version of Bloom or a newer
one. This is also the way to move from SQLite to PostgreSQL, or back.

WARNING: Everything comes back exactly as it was. That includes what somebody removed or
revoked after the backup: accounts, sessions, invites, password reset links, and credentials
work again. What had ended before the backup is still ended.

1. Stop Bloom. Two of them would do the same work.

   ```bash
   docker compose stop bloom
   ```

2. Make room for a new database. Keep the old one until you have checked the new one.
   - SQLite: move the old files away. The restore refuses every file with that name, also an
     empty one, and a log that is left beside it.

     ```bash
     mkdir data/before && mv data/bloom.db* data/before/
     ```

   - PostgreSQL: create a new database, and set `BLOOM_DB_DSN` to it. The database user must be
     allowed to create a schema there. The owner of the database is. For another user, an
     administrator can run `GRANT CREATE ON DATABASE <name> TO <user>`. Do not go through a
     connection pooler.
3. Set `BLOOM_SECRET_KEY` to the key of the backup.
4. Check the free space. The new database needs about as much as the old one.
5. Restore the file.

   ```bash
   docker compose run --rm -T bloom restore --yes < bloom-backup.zip
   ```

6. Start Bloom, and sign in.

   ```bash
   docker compose up -d
   ```

Without `--yes`, the command shows the date of the backup and asks at the terminal. A
container with `-T` has none.

To go back to the database from before, stop Bloom and use it again. A restore never changes it.

| Exit code | Meaning |
|---|---|
| 0 | restored |
| 1 | failed for another reason; the message says which |
| 3 | not confirmed |
| 4 | there is a database already |
| 5 | `BLOOM_SECRET_KEY` is not the key of the backup |
| 6 | the file is cut, or was changed |
| 7 | the backup is from a later version of Bloom |
| 8 | PostgreSQL cannot hold a text of the backup |

Bloom builds the new database in a private place, upgrades it, and gives it its name as the last
step. So there is a complete database or none, also after an error, a kill, or a full disk. When
another Bloom has made a database there in the meantime, the restore ends with 4 and leaves it alone.

A killed restore leaves its private place. In SQLite, that is a file such as
`bloom.db.bloom_restore_<number>` beside the database. In PostgreSQL, it is a schema
`bloom_restore_<number>`. The next restore removes it. You can also remove it yourself when no
restore runs.

SQLite needs a file system with hard links for the last step. When yours has none, restore into
another folder, and then move the file.

For a restore into PostgreSQL, `BLOOM_DB_DSN` must go to the server itself, and not through a pooler
that shares connections. The restored tables have no grants for other database users. When another
user reads them, for example for reports, give these grants again, also when they are default
privileges of the schema.

Exit code 8 is rare. PostgreSQL cannot store a zero byte or invalid UTF-8 in a text, and SQLite
can. The message names the table, the column, and the record. Bloom does not change the text.
Restore the file into SQLite instead.

### What Bloom does after a restore

Work that waited in the backup goes on. Some of it can have happened since:

| Work | What happens |
|---|---|
| approved request | Bloom looks for the title at Radarr or Sonarr. It adds the title only when it is missing |
| end date | applied as it stands in the backup, also when it was changed later |
| unfinished signup | Bloom looks for the user on the media server first |
| message | can arrive a second time |
| download that was not sent yet | it can have been sent since. Bloom looks for its job at the [download client](download-clients.md#follow-the-downloads), and follows it when it is there. Otherwise the download is **Uncertain**, and you decide. Bloom does not send it by itself |
| indexer with a [cookie of your browser](indexers.md#sites-that-need-the-cookie-of-your-browser) | begins again with the cookie that you entered. When the site has changed it since, it can need a new one, and **Settings → Indexers** says so |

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
