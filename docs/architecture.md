# Architecture

Bloom is one Go binary. It serves the JSON API and the embedded web app, and runs its
background workers in the same process.

```mermaid
flowchart TB
    browser(["Browser"]) --> web["<b>internal/api/web</b><br/>embedded web app"]
    browser --> http["<b>internal/api/http</b><br/>API, sessions, permissions"]
    http --> services["<b>Services</b><br/>invite · mediauser · request<br/>stats · catalog · notify"]
    workers["<b>Workers</b><br/>playback · catalog sync · imports<br/>fulfilment · notifications · end dates · calendar · backups"] --> services
    services --> core["<b>internal/core</b><br/>domain types and interfaces"]
    db["<b>internal/db</b>"] -. "implements" .-> core
    adapters["<b>Adapters</b><br/>jellyfin · radarr · sonarr · tmdb<br/>discord · email · webhook"] -. "implements" .-> core
    db --- sql[("SQLite or<br/>PostgreSQL")]
    adapters --- ext["Other services"]

    classDef edge fill:#0e7490,stroke:#22d3ee,color:#ffffff
    classDef service fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef core fill:#7c3aed,stroke:#c4b5fd,color:#ffffff
    classDef store fill:#14532d,stroke:#4ade80,color:#ffffff
    class browser,web,http edge
    class services,workers,db,adapters service
    class core core
    class sql,ext store
```

## Where things are

| Path | Contents |
|---|---|
| `cmd/bloom` | the entry point: configuration and signals only |
| `internal/runtime` | wiring, startup order, shutdown, and the commands |
| `internal/core` | domain types, rules, and the interfaces that others implement |
| `internal/api/http`, `internal/api/web` | the API, and the handler for the web app |
| `internal/db` | migrations, queries, and one adapter for each database |
| `internal/backup` | the file of a backup: how it is written, checked, and read |
| `internal/config` | loading and checking of settings |
| `internal/mediaserver`, `downloadmanager`, `metadata`, `notify`, `oidc` | connections to other services |
| `internal/connection` | whether each of these services answers, and since when not |
| `internal/trail` | the steps of each request for a title, and who sees what of them |
| `internal/calendar` | the release dates of wanted titles |
| `internal/alert` | which failures last, and the messages about them |
| `internal/playback`, `stats`, `catalog`, `importer` | statistics and history |
| `internal/request`, `fulfilment`, `ratings` | requests |
| `internal/invite`, `mediauser`, `accountmedia` | people and invites |
| `internal/downloader` | the clients for SABnzbd, NZBGet, and qBittorrent, and in `registry` their settings, their credentials, and their checks. Each registered client has one object, which keeps its session |
| `internal/indexer` | sites that list releases: their settings and keys, the check of a site, its regular light call, and the searches of people. The reader for definitions of sites without an API is not used yet |
| `internal/downloader` | the clients for SABnzbd, NZBGet, and qBittorrent, and in `registry` their settings, their credentials, and their checks. Each registered client has one object, which keeps its session. `queue` is the worker that sends downloads and follows their jobs ([ADR 0018](../decisions/0018-mark-and-intent-of-a-download.md)). It is not used yet |
| `internal/indexer` | sites that list releases: their settings and keys, the check of a site, and its regular light call. The reader for definitions of sites without an API is not used yet |
| `internal/outbound` | which addresses a call may reach, and who gets a credential |
| `internal/telemetry` | logs, metrics, traces, health, and security events |
| `api/openapi.yaml` | the API contract |
| `web/` | the web app; see [its README](../web/README.md) |

## Add a route, a worker, or a module

`listModules` in `internal/runtime/modules.go` lists what Bloom consists of. Each entry
gives its name, routes, permissions, workers, connections, and items for the trail of a title, and
the capabilities that it provides and needs. Bloom checks the list when it starts, and stops with a message when a name or a
route appears twice, a permission has no owner, or nothing provides what a module needs.

The platform, requests, people, statistics, and discovery each have a `module_<name>.go`
there. It holds the entry and the code that builds the area. `runtime.go` only calls these
in the order in which the areas need each other.

- **A route:** add it, with its access rule, to the list of its area in
  `internal/api/http`, such as `routes_discovery.go`. Then run
  `go test ./internal/runtime -run TestRouteTableIsUnchanged -update` and commit the
  changed line of the route table. A GET route also needs an entry in
  `test/runtime/pages/pages.go`, which the outage check reads.
  Every route needs its lines in `test/runtime/access/matrix.txt`. Write its rules first:
  the permission that it needs, and who may use the record of another person. A test derives
  each decision from them. The results below come from `scripts/verify-workers.sh --access`.
  Read each one before you copy it. A route that changes something also needs a valid call in
  `calls.go` beside it.
- **A worker:** give it a `Run` method that ends with its context. Add it with a name to
  the entry of its area, and to `TestRunStartsEveryWorker`. It starts when the server
  answers. If it returns an error, Bloom stops and names the worker.
- **A connection to another service:** implement `core.ConnectionChecker` in its package, and
  add it to `connections` in the entry of its area. One worker of the platform then checks
  each connection, and the API shows the result. Check only what costs nothing at the other
  end. Notification channels are not in it, because a check there sends a message.
- **A cause of an alert:** implement `core.AlertSource` in the package that knows the cause, and
  add it to `alerts` in the entry of its area. Report every cause each time, as present,
  absent, or unknown. The platform counts the time, and tells the channels. When a wider cause
  hides a narrower one, set `Held` for the narrower one: its time counts, and it does not open.
  Connections and indexers have alerts already.
- **A module:** write its spec first. Then add `routes_<name>.go` in `internal/api/http`,
  `module_<name>.go` in `internal/runtime`, and one line in `listModules`. Add the routes to
  `routeAreas` in the tests of `internal/api/http` too.
- **A module with a switch:** set `gate` in its entry. Its workers then start and stop with
  the switch, without a restart. Its routes answer `404` with `module_disabled` while it is off, and
  it is in `GET /api/v1/modules`. The platform keeps the switches in `module_switches`.
  `needsModules` names other modules with a switch that must be on while it is. The store checks
  that in the transaction of each switch.
  The workers must return soon after their context ends. Send each call to an outside service
  through `core.ModuleGate`, with the context of the worker, and record its result inside that
  call. The tests have a small example in `internal/runtime/trial_module_internal_test.go`.
  [ADR 0013](../decisions/0013-start-and-stop-modules-while-bloom-runs.md) has the limits and the reasons.

## Rules that shape the code

- **Other services are replaceable.** Each one sits behind a small interface in
  `internal/core`. `internal/runtime` connects the implementations by hand.
- **Modules do not import each other.** They meet through interfaces in `internal/core`, and
  `make verify` checks it ([ADR 0012](../decisions/0012-modules-in-one-binary.md)).
- **Both databases are equal.** Every migration exists twice, and one test suite runs on
  both ([ADR 0004](../decisions/0004-sqlite-default-postgres-parity.md)).
- **SQLite writes take turns.** SQLite has one writer and no queue, so `db.Open` puts one
  between `database/sql` and the driver. Every write waits there in the order of arrival.
- **Workers survive restarts and replicas.** They claim work in the database with a lease
  that expires, and they save progress.
- **Secrets are encrypted.** `BLOOM_SECRET_KEY` derives the key. The API accepts
  credentials and never returns them
  ([ADR 0006](../decisions/0006-auth-and-authorization-model.md)).
- **One place decides who calls.** `caller.go` in `internal/api/http` turns a session or an API key
  into an account. A handler cannot tell them apart. A route that changes how somebody signs in has
  `sessionOnly`, and a test asks for that decision on each new route that changes something
  ([ADR 0017](../decisions/0017-api-keys.md)).
- **A call to an address that a person or a site names goes through `internal/outbound`.** It
  checks every address of a name and connects to the one that it checked. It sends credentials to
  the configured scheme, host, and port only, and keeps the address of a call out of errors and
  traces. An upload goes to that address only, once and without redirects, and its error says whether
  the service can have got it. Media servers, Radarr, and Sonarr have their own, older check.
- **Shutdown has one time limit.** Bloom finishes open requests, waits for the workers, and
  then closes the database. A worker can store a last result after its context has ended.

The [decisions](../decisions/) give the reasons. [AGENTS.md](../AGENTS.md) lists the rules
for changes.
