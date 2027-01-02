# Bloom

**Invites, watch statistics, and media requests for your Jellyfin server, in one app.**

Bloom is one self-hosted container with one web page and one sign-in for you and
the people you share your server with. It works next to Jellyfin and does not
replace it.

```mermaid
flowchart LR
    you(["You"]) --> bloom
    people(["Friends and family"]) --> bloom

    bloom["<b>Bloom</b><br/>invites · statistics · requests"]

    bloom <--> jellyfin["<b>Jellyfin</b><br/>users, libraries, playback"]
    bloom --> arr["<b>Radarr and Sonarr</b><br/>downloads"]
    bloom --> meta["<b>TMDB and OMDb</b><br/>posters, details, scores"]
    bloom --> notify["<b>Discord, email, webhooks</b><br/>notifications"]
    bloom --- db[("SQLite or<br/>PostgreSQL")]

    classDef person fill:#0e7490,stroke:#22d3ee,color:#ffffff
    classDef core fill:#7c3aed,stroke:#c4b5fd,color:#ffffff
    classDef service fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef store fill:#14532d,stroke:#4ade80,color:#ffffff
    class you,people person
    class bloom core
    class jellyfin,arr,meta,notify service
    class db store
```

## What you can do

| | |
|---|---|
| **Invite people** | Share a link that creates a Jellyfin user. Set its expiry, number of uses, libraries, stream limits, and how long access lasts. |
| **Manage people** | Disable, limit, or delete Jellyfin users, set an end date, and send one-time password reset links. |
| **See what is playing** | Watch live streams with quality and transcode details. Send a message to a player or stop it. |
| **Explore statistics** | See top titles, active people, busy hours, library use, and full history. People can see their own. |
| **Keep your history** | Import plays from before Bloom, and export everything at any time. |
| **Discover and request** | Browse trending, popular, and upcoming titles, then request a movie or single seasons. |
| **Control requests** | Approve or decline, set quotas, and route to separate targets such as 4K. |
| **Find releases** | Search your Usenet and torrent indexers at once, and save a file. This module is off at first. See [Indexers](docs/indexers.md). |
| **Follow downloads** | Send a release to SABnzbd, NZBGet, or qBittorrent, and see what became of it. This module is off at first too. See [Download clients](docs/download-clients.md). |
| **See what comes out** | Find the release dates of requested and followed titles, and of series in your library. See [Release calendar](docs/requests.md#release-calendar). |
| **Stay informed** | Send request and playback events to Discord, email, or a webhook. |
| **Hear about failures** | Get one message when a service, an indexer, or the backup stays broken, and one when it works again. See [Alerts](docs/notifications.md#alerts). |
| **Sign in your way** | Use a Bloom password, a Jellyfin account, or single sign-on (OpenID Connect), with roles you define. |
| **Use scripts** | Give each script an API key that you can revoke, with the permissions of its account. See [API](docs/api.md#sign-in). |
| **Back up and restore** | Write a backup every day to a folder you choose, and restore it into SQLite or PostgreSQL. See [Back up](docs/install.md#back-up). |

## Quick start

You need Docker with Compose, on an amd64 machine.

**1. Create a folder with a secret key and a first password.**

```bash
mkdir -p bloom/data && cd bloom
cat > .env <<EOF
BLOOM_SECRET_KEY=$(openssl rand -base64 48)
BLOOM_BOOTSTRAP_PASSWORD='choose-a-long-unique-password'
EOF
chmod 600 .env
```

Change the password before you continue. It needs at least 15 characters.

**2. Save this as `compose.yaml` in the same folder.**

```yaml
services:
  bloom:
    image: ghcr.io/bonztm/bloom:main
    user: "1000:1000"          # the owner of ./data; see `id -u` and `id -g`
    restart: unless-stopped
    ports:
      - "8080:8080"
    volumes:
      - ./data:/data
    environment:
      BLOOM_SECRET_KEY: ${BLOOM_SECRET_KEY:?}
      BLOOM_BOOTSTRAP_PASSWORD: ${BLOOM_BOOTSTRAP_PASSWORD:-}
      BLOOM_DB_MIGRATE_ON_STARTUP: "true"
```

**3. Start it.**

```bash
docker compose up -d
```

**4. Open <http://localhost:8080> and sign in as `admin`.** Then delete the
`BLOOM_BOOTSTRAP_PASSWORD` line from `.env` and run `docker compose up -d` again.

> [!IMPORTANT]
> Back up `.env` together with `data/`. Without the same `BLOOM_SECRET_KEY`, Bloom
> cannot read the API keys that it stored.

> [!NOTE]
> To use an address other than `localhost`, put Bloom behind an HTTPS reverse
> proxy. Browsers do not keep the sign-in cookie over plain HTTP. See
> [Install](docs/install.md#put-bloom-behind-https).

## Set it up

The home page shows a checklist until the first two steps are done.

1. **Add Jellyfin.** Create an API key in the Jellyfin dashboard. Then open
   **Settings → Media servers** in Bloom. Invites and statistics now work.
2. **Add a TMDB token.** Open **Settings → Request settings** and paste the *API
   Read Access Token* from your TMDB account. Browsing now works.
3. **Add Radarr or Sonarr** under **Settings → Download managers**.
4. **Create a request profile** under **Settings → Request settings**. It says which
   instance, quality, and folder a request uses. Requests now work.
5. **Invite someone** under **Users → Invites**.

## How a request works

```mermaid
flowchart LR
    ask["Someone<br/>requests a title"] --> check{"Approval<br/>needed?"}
    check -- "yes" --> review["You approve<br/>or decline"]
    check -- "no" --> send
    review -- "approved" --> send["Radarr or Sonarr<br/>gets the title"]
    review -- "declined" --> told["Requester is told"]
    send --> ready["Title appears<br/>in Jellyfin"]
    ready --> done["Requester and<br/>followers are told"]

    classDef step fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef choice fill:#7c3aed,stroke:#c4b5fd,color:#ffffff
    classDef good fill:#14532d,stroke:#4ade80,color:#ffffff
    classDef stop fill:#7f1d1d,stroke:#f87171,color:#ffffff
    class ask,send step
    class check,review choice
    class ready,done good
    class told stop
```

## Guides

| Guide | Read it to |
|---|---|
| [Install](docs/install.md) | use HTTPS or PostgreSQL, back up, or recover access |
| [Upgrade](docs/upgrading.md) | move to a newer version or roll back |
| [Configuration](docs/configuration.md) | look up an environment variable |
| [Accounts and sign-in](docs/accounts.md) | set up roles, single sign-on, or Jellyfin sign-in |
| [People and invites](docs/people.md) | manage who can use your media server |
| [Statistics and history](docs/statistics.md) | understand the numbers, or import and export history |
| [Requests](docs/requests.md) | set up profiles, quotas, and 4K |
| [Notifications](docs/notifications.md) | connect Discord, email, or a webhook |
| [API](docs/api.md) | write a script against Bloom |

## Project status

Bloom has no tagged release yet. The `main` image follows the latest change that
passed every check. Read the [changelog](CHANGELOG.md) before you upgrade.

- **Bugs and ideas:** [open an issue](https://github.com/BonzTM/bloom/issues).
- **Security problems:** follow the [security policy](SECURITY.md). Do not open a
  public issue.
- **Code:** read [CONTRIBUTING.md](CONTRIBUTING.md) and the
  [architecture](docs/architecture.md).

## License

Bloom is free software under the [GNU Affero General Public License v3.0](LICENSE)
(`AGPL-3.0-only`). You can use, change, and share it. If you let other people use a
changed version, also over a network, you must offer them its source code.

*A bloom is a group of jellyfish. It also means growth.*
