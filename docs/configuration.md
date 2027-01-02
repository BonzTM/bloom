# Configuration

Set these as environment variables. Only `BLOOM_SECRET_KEY` is required. Bloom checks every
value at startup and stops with a clear message when one is wrong.

Most settings also have a flag, which wins over the variable. For example, `-http-addr`
replaces `BLOOM_HTTP_ADDR`. Run the image with `-help` to list the flags. Secrets such as
`BLOOM_SECRET_KEY` have no flag.

Durations look like `30s`, `5m`, or `24h`. [.env.example](../.env.example) lists every
variable with its default.

## Essentials

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_SECRET_KEY` | — | **Required. Secret.** At least 32 bytes. Encrypts stored credentials. [Back it up](install.md#back-up) with the database, and never replace it. |
| `BLOOM_PUBLIC_URL` | `http://localhost:8080` | The address people use for Bloom, without a path. Single sign-on needs it. |
| `BLOOM_BOOTSTRAP_USERNAME` | `admin` | Name of the first administrator. |
| `BLOOM_BOOTSTRAP_PASSWORD` | — | **Secret.** Creates the first administrator when no account exists. Remove it after you sign in. `create-admin` also reads it. |

## Database

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_DB_DRIVER` | `sqlite` | `sqlite` or `postgres`. |
| `BLOOM_DB_DSN` | `bloom.db` in the working folder | Database address. **Secret.** Required for PostgreSQL. The container image uses `/data/bloom.db`. SQLite needs foreign keys: Bloom adds that option when it is missing and does not start when it is off. `busy_timeout` is how long a write waits for its turn, in milliseconds. |
| `BLOOM_DB_MAX_OPEN_CONNS` | `25` | Pool cap on open connections. |
| `BLOOM_DB_MAX_IDLE_CONNS` | `25` | Pool idle floor; must be `<=` max open. |
| `BLOOM_DB_CONN_MAX_LIFETIME` | `30m` | Bound on connection age. |
| `BLOOM_DB_CONN_MAX_IDLE_TIME` | `5m` | Reap idle connections after this long. |
| `BLOOM_DB_MIGRATE_ON_STARTUP` | `false` | Apply migrations at startup. Use it with one container. With several replicas, run `-migrate` first. |

## Web server

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_HTTP_ADDR` | `:8080` | Listen address for the HTTP server. |
| `BLOOM_HTTP_READ_HEADER_TIMEOUT` | `5s` | Bound on reading request headers. |
| `BLOOM_HTTP_READ_TIMEOUT` | `15s` | Bound on reading a request including the body. |
| `BLOOM_HTTP_WRITE_TIMEOUT` | `15s` | Bound on writing a response. |
| `BLOOM_HTTP_IDLE_TIMEOUT` | `60s` | Idle keep-alive connection lifetime. |
| `BLOOM_HTTP_MAX_BODY_BYTES` | `1048576` | Cap on non-streaming request bodies. |
| `BLOOM_SHUTDOWN_GRACE` | `15s` | Total time for a clean stop. Bloom ends at most a second later, also when something in it hangs. Keep it below the limit of your platform, and above twice your longest request. |
| `BLOOM_TRUSTED_PROXY_CIDRS` | — | Address ranges of your reverse proxies, with commas. Bloom reads `X-Forwarded-For` only from them. |

## Sign-in and sessions

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_SESSION_COOKIE_SECURE` | `true` | Send the session cookie only over HTTPS. Turn it off only for local development. |
| `BLOOM_SESSION_LIFETIME` | `720h` | Longest life of a browser session (30 days). |
| `BLOOM_SESSION_IDLE_TIMEOUT` | `168h` | End a session after this time without a request (7 days). Bloom stores the time of a request only when it moves the end by 1 %, so a session can end up to 1 % earlier. Cannot be longer than the lifetime. |
| `BLOOM_LOGIN_RATE_REFILL_INTERVAL` | `1m` | Time until one more attempt is allowed, for each address and for each username, invite code, or reset code. |
| `BLOOM_LOGIN_RATE_BURST` | `5` | Attempts allowed at once. |
| `BLOOM_LOGIN_RATE_MAX_KEYS` | `10000` | Addresses, usernames, and codes to keep in memory. `2`-`100000`. |
| `BLOOM_LOGIN_MAX_CONCURRENT` | `4` | Password checks at the same time. More attempts get `503`. `1`-`64`. |

## Single sign-on

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_OIDC_ENABLED` | `false` | Turn single sign-on on. Bloom then contacts the provider at startup and stops when it cannot. |
| `BLOOM_OIDC_DISPLAY_NAME` | `OpenID Connect` | Name on the sign-in button. 1-80 bytes. |
| `BLOOM_OIDC_ISSUER_URL` | — | **Required.** Issuer address of the provider. HTTPS. |
| `BLOOM_OIDC_CLIENT_ID` | — | **Required.** Client ID. |
| `BLOOM_OIDC_CLIENT_SECRET` | — | **Required. Secret.** Client secret. Environment only, never a flag. |
| `BLOOM_OIDC_REDIRECT_URL` | — | **Required.** `BLOOM_PUBLIC_URL` plus `/api/v1/auth/oidc/callback`. |
| `BLOOM_OIDC_SCOPES` | `openid profile email` | Scopes to request, with spaces. Must include `openid`. At most 16. |
| `BLOOM_OIDC_USERNAME_CLAIM` | `preferred_username` | Claim that gives the Bloom username. |
| `BLOOM_OIDC_ROLE_CLAIM` | — | Claim that lists roles or groups. |
| `BLOOM_OIDC_ROLE_MAP` | — | Claim values to Bloom roles, such as `bloom-admins=owner,bloom-users=member`. At most 64. Needs a role claim. |
| `BLOOM_OIDC_DEFAULT_ROLE` | — | Role for new people when no mapping applies. Empty means that Bloom creates no accounts. |
| `BLOOM_OIDC_ALLOW_INSECURE_ISSUER` | `false` | Allow HTTP for a provider on `localhost`. Development only. |
| `BLOOM_OIDC_DISCOVERY_TIMEOUT` | `5s` | Limit for provider discovery at startup. `100ms`-`30s`. |
| `BLOOM_OIDC_TOKEN_EXCHANGE_TIMEOUT` | `5s` | Limit for the code exchange. `100ms`-`30s`. |
| `BLOOM_OIDC_JWKS_FETCH_TIMEOUT` | `5s` | Limit for reading the signing keys. `100ms`-`30s`. |

The required values are required only when single sign-on is on.

## Playback and statistics

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_PLAYBACK_POLL_ACTIVE` | `5s` | Time between checks while something plays. `1s`-`60s`. |
| `BLOOM_PLAYBACK_POLL_IDLE` | `30s` | Time between checks while nothing plays. `5s`-`10m`. |
| `BLOOM_PLAYBACK_MISSED_POLLS` | `3` | Checks without the session before a watch closes. Failed checks do not count. `1`-`100`. |
| `BLOOM_PLAYBACK_RESUME_WINDOW` | `5m` | Time in which the same title continues the earlier watch. `1s`-`24h`. |
| `BLOOM_PLAYBACK_STORE_TIMEOUT` | `5s` | Limit for each playback database operation. `100ms`-`30s`. |
| `BLOOM_STATS_CACHE_TTL` | `30s` | How long a report is reused. `0` turns this off. |
| `BLOOM_LIBRARY_SYNC_INTERVAL` | `1h` | Time between full reads of the libraries. `5m`-`24h`. |
| `BLOOM_IMPORT_TRANSFER_TIMEOUT` | `10m` | Limit for one import upload, history export, or download of a backup. `30s`-`2h`. |
| `BLOOM_IMPORT_WORKER_INTERVAL` | `10s` | Time between checks for import jobs. `1s`-`1h`. |

## Backup

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_BACKUP_DIR` | — | Full path of a directory for one backup a day. Bloom keeps the newest 14. Without it, there is no daily backup. Every process needs the same directory. See [Back up every day](install.md#back-up-every-day). |

## Requests and metadata

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_METADATA_REGION` | `US` | Two-letter country code, in capitals, for streaming services, age ratings, and release dates. |
| `BLOOM_REQUEST_AVAILABILITY_SOURCE` | `media_server` | What makes a request available: `media_server` or `download_manager`. |
| `BLOOM_REQUEST_AVAILABILITY_INTERVAL` | `5m` | Time between checks while requests are open. `1m`-`24h`. |

## Invites and notifications

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_INVITE_RECONCILE_INTERVAL` | `5m` | Time between retries of unfinished signups. `1s`-`1h`. |
| `BLOOM_INVITE_STORE_TIMEOUT` | `5s` | Limit for each database operation of those retries. `100ms`-`30s`. |
| `BLOOM_NOTIFY_RETENTION` | `720h` | How long the delivery log is kept (30 days). |
| `BLOOM_NOTIFY_WORKER_INTERVAL` | `5s` | Time between checks for messages to send. `1s`-`1h`. |

## Logs and traces

| Variable | Default | Purpose |
|---|---|---|
| `BLOOM_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |
| `BLOOM_LOG_FORMAT` | `json` | `json` or `text`. |
| `BLOOM_OTLP_ENDPOINT` | — | OTLP/HTTP trace collector as `host:port`. Empty means no traces. |
| `BLOOM_OTLP_INSECURE` | `false` | Send traces over plain HTTP. |
| `BLOOM_TRACE_SAMPLE_RATIO` | `1.0` | Share of requests to trace, `0` to `1`. |
