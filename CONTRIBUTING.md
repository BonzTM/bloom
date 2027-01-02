# Contributing to Bloom

Thank you for helping. For a large change, open an issue first, so that we can agree on
the direction.

## Set up

You need Go 1.27 or newer and the Node.js version in [web/.nvmrc](web/.nvmrc). Go installs
the other tools.

```bash
git clone https://github.com/BonzTM/bloom.git
cd bloom
make web-ci                                          # frontend packages
export BLOOM_SECRET_KEY="$(openssl rand -base64 48)"
export BLOOM_BOOTSTRAP_PASSWORD='choose-a-long-unique-password'
export BLOOM_DB_MIGRATE_ON_STARTUP=true
make run                                             # http://localhost:8080
```

Keep the same `BLOOM_SECRET_KEY` while you use the same `bloom.db`. Bloom does not read
`.env` by itself.

- `docker compose up --build bloom` runs the same code in a container.
- `docker compose --profile postgres up --build bloom-postgres` uses PostgreSQL.
- For frontend work with live reload, see [web/README.md](web/README.md).

## Find your way

| Page | Contents |
|---|---|
| [Architecture](docs/architecture.md) | how the code fits together |
| [AGENTS.md](AGENTS.md) | the rules for changes, and where each change belongs |
| [Decisions](decisions/) | why things are the way they are |
| [Coding handbook](https://github.com/BonzTM/coding-handbook) | the engineering standards behind this repository |

## Test

| Command | Checks |
|---|---|
| `make test` | the Go tests |
| `make web-verify` | the frontend |
| `make verify` | everything that CI requires, except PostgreSQL |
| `make verify-runtime` | the built program with an empty database; run `make web-build` first |
| `make verify-workers` | the background work of the built program, and what every person gets from every route, on SQLite and PostgreSQL; needs `make web-build` and Docker |
| `make verify-upgrade` | an installation of an older version after an upgrade and after the step back, on both databases; needs the same and Chrome |
| `make verify-upgrade-before` | the same from the version directly before, for a change to a migration; CI runs it for each pull request that has one. When you change on purpose who may call a route, name the route in `checkRoutes`, or this run is red |
| `make definitions-report` | how many of the public site definitions Bloom can use, and why not the others; CI demands 549; downloads the set once |
| `make verify-backup` | a backup during writes, and its restore into each database and a later version; needs the same |

Run the database tests on PostgreSQL too when you change SQL:

```bash
docker run --rm -d -p 5432:5432 -e POSTGRES_USER=bloom -e POSTGRES_PASSWORD=bloom \
  -e POSTGRES_DB=bloom postgres:16
BLOOM_TEST_POSTGRES_DSN='postgres://bloom:bloom@localhost:5432/bloom?sslmode=disable' \
  go test -tags=integration ./internal/db/...
```

## Change the database

1. Add two migrations with the same name, one in `internal/db/migrations/sqlite/` and one
   in `internal/db/migrations/postgres/`. Each has an up and a down part.
2. Write queries in `internal/db/queries/` that work on both databases.
3. Run `go tool sqlc generate` and commit the result.
4. Add a new table to `backupTables` in `internal/db/backup.go`, or a backup fails
   ([ADR 0014](decisions/0014-backup-independent-of-the-database.md)).
5. Never change or remove a migration that was released. A restore builds the schema of an old
   backup with them.

## Send a pull request

1. Branch from `main` with a prefix such as `feature/`, `fix/`, or `chore/`.
2. Keep the change small, ideally below 400 lines, with one purpose.
3. Add tests that fail without the change.
4. Update what the change affects: `api/openapi.yaml`, `.env.example`,
   [docs/configuration.md](docs/configuration.md), the guides, and `CHANGELOG.md`.
5. Give the pull request a [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/)
   title. It becomes the commit on `main`.
6. Explain why in the description, and fill in the proof section. CI checks it.

Do not add tool names or generated-by lines to commits, comments, or pull requests.

Your contribution is licensed under the [license of the project](LICENSE), AGPL-3.0-only.

Until the first release, change an accepted decision in place, in [decisions/](decisions/).
From then on, add a new record and do not rewrite the old one.

## Report a problem

- Bugs and ideas: [open an issue](https://github.com/BonzTM/bloom/issues).
- Security problems: follow the [security policy](SECURITY.md).
