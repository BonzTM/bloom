# Bloom web app

The Bloom user interface: React 19, React Router, TanStack Query, and Vite. The Go binary
embeds the build and serves it from the same address as the API
([ADR 0002](../decisions/0002-embed-spa-in-binary.md),
[ADR 0003](../decisions/0003-react-frontend-stack.md)).

## Run it

Use the Node.js version in [.nvmrc](.nvmrc).

```bash
npm ci
cp .env.example .env
npm run dev
```

Vite sends `/api`, `/livez`, and `/readyz` to Bloom on `http://localhost:8080`. To work
without a server, set `VITE_ENABLE_MSW=true`. The browser then uses the same mock API as
the tests.

`VITE_API_BASE_URL` is optional. The default is the address of the page. Every `VITE_`
value is public, so never put a secret in one.

## Find your way

| Path                   | Contents                                                                 |
| ---------------------- | ------------------------------------------------------------------------ |
| `src/app/`             | router, navigation, providers, and error pages                           |
| `src/routes/`          | one file for each page, and the permission guard                         |
| `src/features/<area>/` | everything for one API area: schemas, API calls, queries, and components |
| `src/components/`      | shared presentation components                                           |
| `src/lib/api/`         | the one place that calls `fetch`: limits, timeouts, and typed errors     |
| `src/mocks/`           | the mock API for tests and offline work                                  |
| `src/test/`            | test setup                                                               |

## Rules

- The server authorizes every request. Permission checks here only decide what to show.
- Parse every response with Zod. Schemas drop fields that they do not know, so that the
  server can add fields first. A missing required field is an error.
- Tests find elements by role and name. A request without a mock fails the test.

## Check and build

```bash
npm run verify     # format, lint, types, tests, audit, and build
```

`npm run build` writes to `../internal/api/web/dist/`. The build leaves the mock worker out,
unless `VITE_ENABLE_MSW=true` is set. After an MSW upgrade, run
`npx msw init public --save`.
