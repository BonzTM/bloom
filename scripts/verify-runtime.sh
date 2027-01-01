#!/usr/bin/env bash
# Builds bloom, starts it on a free loopback port with an empty database, uses it
# as an operator does, and keeps the evidence.
#
# Usage: scripts/verify-runtime.sh          run every check, then stop
#        scripts/verify-runtime.sh --keep   start, sign in, and stay up for manual
#                                           checks until Ctrl-C
#        --postgres   use a disposable PostgreSQL container, not SQLite
#   BLOOM_BIN=<path>     drive this binary instead of a fresh build, for example
#                        one from the base commit
#   EVIDENCE_DIR=<path>  keep the evidence here (default: a new temporary folder)
#
# Exit 0: every check passed. Exit 1: a check failed. Exit 2: it could not run.
set -uo pipefail

# Settings of the developer's shell must not reach the program under test: they can
# name a real server. Only these variables pass.
if [ -z "${VERIFY_CLEAN_ENV:-}" ]; then
  keep=(VERIFY_CLEAN_ENV=1)
  for variable in PATH HOME TMPDIR LANG EVIDENCE_DIR BLOOM_BIN \
    DOCKER_HOST DOCKER_CONTEXT DOCKER_CONFIG XDG_RUNTIME_DIR; do
    if [ -n "${!variable:-}" ]; then keep+=("$variable=${!variable}"); fi
  done
  exec env -i "${keep[@]}" bash "${BASH_SOURCE[0]}" "$@"
fi

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
evidence="${EVIDENCE_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/bloom-evidence.XXXXXX")}"
work="$(mktemp -d "${TMPDIR:-/tmp}/bloom-verify.XXXXXX")"
# Without this check, an empty path would point below the root folder.
if [ -z "$evidence" ] || [ ! -d "$work" ]; then
  echo "verify-runtime: cannot create a temporary folder" >&2
  exit 2
fi
owner_password="plum-orbit-lantern-42-quiet"
viewer_password="plum-orbit-lantern-43-quiet"
failed=0
server=""
keep_up=no
engine=sqlite
postgres="bloom-verify-$$"

die() { echo "verify-runtime: $*" >&2; exit 2; }

stop_server() {
  [ -n "$server" ] || return 0
  local try
  kill -TERM "$server" 2>/dev/null
  for try in {1..200}; do
    kill -0 "$server" 2>/dev/null || break
    [ "$try" -lt 200 ] || kill -KILL "$server" 2>/dev/null
    sleep 0.1
  done
  wait "$server" 2>/dev/null
  local status=$?
  server=""
  return "$status"
}

cleanup() {
  stop_server
  if [ "$engine" = postgres ]; then docker rm -f "$postgres" >/dev/null 2>&1; fi
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

record() {
  printf '%s\t%s\t%s\n' "$1" "$2" "$3" | tee -a "$evidence/results.tsv"
  if [ "$1" = FAIL ]; then failed=1; fi
}

# check <name> <evidence file> <command...>
check() {
  local name="$1" file="$2"
  shift 2
  if "$@"; then record PASS "$name" "$file"; else record FAIL "$name" "$file"; fi
}

free_port() {
  python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'
}

build() {
  if [ -n "${BLOOM_BIN:-}" ]; then
    bin="$(realpath -- "$BLOOM_BIN")" || die "BLOOM_BIN does not exist"
    return
  fi
  [ -f "$repo/internal/api/web/dist/index.html" ] || die "no frontend build; run: make web-ci web-build"
  bin="$work/bloom"
  (cd "$repo" && CGO_ENABLED=0 go build -o "$bin" ./cmd/bloom) || die "the build failed"
}

configure() {
  local port
  port="$(free_port)" || die "no free port"
  base="http://127.0.0.1:$port"
  export BLOOM_HTTP_ADDR="127.0.0.1:$port" BLOOM_PUBLIC_URL="$base" BLOOM_SESSION_COOKIE_SECURE=false
  export BLOOM_SECRET_KEY="runtime-check-only-0123456789abcdef"
  export BLOOM_DB_DRIVER=sqlite
  export BLOOM_DB_DSN="file:$work/bloom.db?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
  if [ "$engine" = postgres ]; then start_postgres; fi
}

# The driver writes accounts with published passwords, so it never takes the
# address of an existing database.
start_postgres() {
  local try port
  docker run -d --rm --name "$postgres" -p 127.0.0.1::5432 -e POSTGRES_USER=bloom \
    -e POSTGRES_PASSWORD=bloom -e POSTGRES_DB=bloom postgres:16-alpine >/dev/null || die "PostgreSQL did not start"
  for try in {1..60}; do
    # -h 127.0.0.1 skips the server that only runs the init scripts.
    if docker exec "$postgres" pg_isready -q -h 127.0.0.1 -U bloom -d bloom; then break; fi
    [ "$try" -lt 60 ] || die "PostgreSQL was not ready"
    sleep 0.5
  done
  port="$(docker port "$postgres" 5432/tcp | head -n 1 | sed 's/.*://')"
  export BLOOM_DB_DRIVER=postgres BLOOM_DB_DSN="postgres://bloom:bloom@127.0.0.1:$port/bloom?sslmode=disable"
}

start_server() {
  local try
  "$bin" -migrate >"$evidence/migrate.log" 2>&1 || die "the migration failed; see $evidence/migrate.log"
  BLOOM_BOOTSTRAP_PASSWORD="$owner_password" "$bin" >"$evidence/server.log" 2>&1 &
  server=$!
  for try in {1..60}; do
    if curl -fsS -m 2 -o /dev/null "$base/readyz" 2>/dev/null; then return; fi
    kill -0 "$server" 2>/dev/null || die "bloom stopped; see $evidence/server.log"
    sleep 0.25
  done
  die "bloom was not ready after $try tries; see $evidence/server.log"
}

# call <evidence name> <cookie jar or -> <curl arguments...>: keeps status and body.
call() {
  local name="$1" jar="$2"
  shift 2
  if [ "$jar" != - ]; then set -- -b "$work/$jar" -c "$work/$jar" "$@"; fi
  curl -sS -m 10 -o "$evidence/$name.json" -w '%{http_code}' "$@" >"$evidence/$name.status"
}

login() {
  call "$1" "$2" -H 'Content-Type: application/json' \
    -d "{\"username\":\"$3\",\"password\":\"$4\"}" "$base/api/v1/auth/login"
}

status_is() { [ "$(cat "$evidence/$1.status")" = "$2" ]; }
body_has() { grep -qF -- "$2" "$evidence/$1.json"; }

drive_page() {
  call page - "$base/"
  check "page: the binary serves the built frontend" page.json body_has page '<script type="module"'
}

drive_sign_in() {
  login owner owner.jar admin "$owner_password"
  check "sign-in: the first administrator is an owner" owner.json body_has owner '"roles":["owner"]'
  login wrong - admin "not-the-password"
  check "sign-in: a wrong password gets 401" wrong.status status_is wrong 401
}

# Each denial is next to the same call that succeeds for the owner.
drive_permissions() {
  call create owner.jar -H 'Content-Type: application/json' \
    -d "{\"username\":\"viewer\",\"password\":\"$viewer_password\",\"role_ids\":[]}" "$base/api/v1/accounts"
  check "accounts: the owner creates an account" create.status status_is create 201
  login viewer viewer.jar viewer "$viewer_password"
  call list-owner owner.jar "$base/api/v1/accounts"
  check "accounts: the owner sees the new account" list-owner.json body_has list-owner '"username":"viewer"'
  call list-viewer viewer.jar "$base/api/v1/accounts"
  check "permissions: an account without a role gets 403" list-viewer.status status_is list-viewer 403
  call list-nobody - "$base/api/v1/accounts"
  check "permissions: a visitor gets 401" list-nobody.status status_is list-nobody 401
}

# Without this, Bloom would download the public definitions as soon as Indexers is on.
# scripts/verify-workers.sh checks the download with its own source.
hold_definitions() {
  local wait="INSERT INTO definition_source (id, retry_at) VALUES (1, '2999-01-01T00:00:00.000000Z')"
  if [ "$engine" = postgres ]; then
    docker exec "$postgres" psql -q -U bloom -d bloom -c "$wait"
  else
    python3 -c 'import sqlite3, sys; c = sqlite3.connect(sys.argv[1], timeout=5); c.execute(sys.argv[2]); c.commit()' "$work/bloom.db" "$wait"
  fi || die "cannot hold the download of the definitions"
}

# A new module starts off. Only an administrator can turn it on.
drive_modules() {
  local body='{"enabled":true}' json='Content-Type: application/json' began
  call modules owner.jar "$base/api/v1/modules"
  check "modules: each starts off" modules.json body_has modules '{"items":[{"name":"indexers","enabled":false,"status":"off"},{"name":"downloaders","enabled":false,"status":"off"}]}'
  call module-viewer viewer.jar -X PUT -H "$json" -d "$body" "$base/api/v1/modules/indexers"
  check "modules: an account without a role cannot turn it on" module-viewer.status status_is module-viewer 403
  call module-nobody - -X PUT -H "$json" -d "$body" "$base/api/v1/modules/indexers"
  check "modules: a visitor gets 401" module-nobody.status status_is module-nobody 401
  call module-unknown owner.jar -X PUT -H "$json" -d "$body" "$base/api/v1/modules/requests"
  check "modules: a feature of today has no switch" module-unknown.status status_is module-unknown 404
  call modules-still owner.jar "$base/api/v1/modules"
  check "modules: it is still off" modules-still.json body_has modules-still '"name":"indexers","enabled":false,"status":"off"'
  call module-alone owner.jar -X PUT -H "$json" -d "$body" "$base/api/v1/modules/downloaders"
  check "modules: downloaders needs indexers first" module-alone.status status_is module-alone 409
  check "modules: the answer names indexers" module-alone.json body_has module-alone '"modules":["indexers"]'
  began=$SECONDS
  call module-on owner.jar -X PUT -H "$json" -d "$body" "$base/api/v1/modules/indexers"
  echo "$((SECONDS - began))" >"$evidence/module-wait.txt"
  check "modules: the owner turns it on" module-on.json body_has module-on '"enabled":true,"status":"on"'
  check "modules: the answer waits until every process knows" module-wait.txt test "$(cat "$evidence/module-wait.txt")" -ge 3
  call modules-on owner.jar "$base/api/v1/modules"
  check "modules: it is on" modules-on.json body_has modules-on '"name":"indexers","enabled":true,"status":"on"'
  call module-second owner.jar -X PUT -H "$json" -d "$body" "$base/api/v1/modules/downloaders"
  check "modules: downloaders goes on after indexers" module-second.json body_has module-second '"enabled":true,"status":"on"'
  call module-needed owner.jar -X PUT -H "$json" -d '{"enabled":false}' "$base/api/v1/modules/indexers"
  check "modules: indexers cannot go off before downloaders" module-needed.status status_is module-needed 409
  check "modules: the answer names downloaders" module-needed.json body_has module-needed '"modules":["downloaders"]'
  call modules-both owner.jar "$base/api/v1/modules"
  check "modules: both are still on" modules-both.json body_has modules-both '"name":"downloaders","enabled":true,"status":"on"'
}

drive_sign_out() {
  call foreign owner.jar -X POST -H 'Origin: https://other.example' -H 'Sec-Fetch-Site: cross-site' \
    "$base/api/v1/auth/logout"
  check "session: another site cannot sign the owner out" foreign.status status_is foreign 403
  call still-in owner.jar "$base/api/v1/auth/me"
  check "session: the owner is still signed in" still-in.status status_is still-in 200
  cp "$work/owner.jar" "$work/copied.jar"
  call out owner.jar -X POST "$base/api/v1/auth/logout"
  call replay copied.jar "$base/api/v1/auth/me"
  check "session: a copied cookie is dead after sign-out" replay.status status_is replay 401
}

drive_shutdown() {
  local status=0
  stop_server || status=$?
  echo "$status" >"$evidence/shutdown.txt"
  check "shutdown: SIGTERM ends with exit 0" shutdown.txt test "$status" = 0
  check "log: no password or key is in the log" server.log log_is_clean
}

log_is_clean() {
  [ -s "$evidence/server.log" ] &&
    ! grep -qF -e "$owner_password" -e "$viewer_password" -e "$BLOOM_SECRET_KEY" "$evidence/server.log"
}

keep_running() {
  login owner owner.jar admin "$owner_password"
  status_is owner 200 || die "the sign-in failed"
  echo "bloom:    $base (admin / $owner_password)"
  echo "cookies:  $work/owner.jar"
  echo "evidence: $evidence"
  wait "$server"
}

for argument in "$@"; do
  case "$argument" in
    --keep) keep_up=yes ;;
    --postgres) engine=postgres ;;
    *) die "unknown argument: $argument" ;;
  esac
done
mkdir -p "$evidence" || die "cannot create $evidence"
: >"$evidence/results.tsv"
build
configure
start_server
if [ "$keep_up" = yes ]; then keep_running; exit 0; fi
drive_page
drive_sign_in
drive_permissions
hold_definitions
drive_modules
drive_sign_out
drive_shutdown
echo "evidence: $evidence"
exit "$failed"
