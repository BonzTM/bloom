#!/usr/bin/env bash
# Builds bloom, starts it against stand-ins for the outside services, and shows
# that each kind of background work goes on. Runs on SQLite and on a disposable
# PostgreSQL container at the same time.
#
# At the same time, a download manager stops, once by refusing connections and once by
# never answering. The outage ends when its checks are done, after about a minute.
#
# Another installation shows who can do what: every person calls every route. The calendar of
# spec 0006 and the definitions of spec 0007 have their own installations too.
#
# Usage: scripts/verify-workers.sh [--outage | --access | --without-access | --calendar | --indexers | --alerts | --upgrade [--real-lease] | --backup [--large] | --restore]
#                                  [--sqlite | --postgres]
#   --outage                  check only the outage, for the 2 minutes of AC-3 in spec 0002
#   --access                  check only who can do what (OP-7 in spec 0006)
#   --without-access          check everything else. CI runs the two on machines of their own
#   --calendar                check only the calendar with 1,001 titles, for OP-3 in spec 0006
#                             (about 6 minutes: Bloom makes at most 4 calls a second)
#   --indexers                check only the sites and the download clients, with the 10 minutes of IX-1 in spec 0004
#   --alerts                  check only the alerts after 5 searches in real time, for OP-5 in
#                             spec 0006. It moves no time, so it takes about 55 minutes,
#                             nearly all of it waiting. CI does not run it
#   --upgrade                 check the upgrade from an older version, not the workers
#   --backup                  check only the backup and the restore (OP-11 and OP-14 to
#                             OP-16 in spec 0006)
#   --large                   with --backup, a database of 1 GB, as OP-11 asks. Without
#                             it, 100 MB, because CI has neither the time nor the disk
#   --restore                 check only the restore
#   --real-lease              after the step back, wait the ten minutes of a dispatch
#                             lease, and do not move its stored end
#   --sqlite, --postgres      check only that database
#   BASE_BIN=<path>           the older version, with its own frontend (default: a
#                             build of BASE_COMMIT)
#   BASE_COMMIT=<commit>      the older version to build, and the routes and pages of BASE_BIN
#                             (default: b0d19a3)
#   CHROME=<path>             the browser for the pages (default: an installed Chrome)
#   BLOOM_BIN=<path>          drive this binary instead of a fresh build
#   EVIDENCE_DIR=<path>       keep the evidence here (default: a new temporary folder)
#   REPEAT_SYNC=yes           only for a binary older than 57ac91a, whose library sync
#                             can fail on SQLite: ask again, and print a NOTE
#   STANDIN_ADDRESS=<ip>      private address of this machine for the stand-ins
#                             (default: the one of the Docker bridge)
#
# Exit 0: every check passed. Exit 1: a check failed. Exit 2: it could not run.
# Bloom gets only the settings of the harness, so no other BLOOM_* variable reaches it.
set -uo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
engines=sqlite,postgres
mode=workers
options=()
base_commit="${BASE_COMMIT:-b0d19a3b90bd842a11369248fe9d1caebf40e85c}"
driver=""
only=""
backup_size=100
# --access runs exactly these checks, and --without-access all others. So no check is in neither.
access_checks='^TestAccess$'

die() { echo "verify-workers: $*" >&2; exit 2; }

for argument in "$@"; do
  case "$argument" in
    --upgrade) mode=upgrade ;;
    --backup) mode=backup ;;
    --restore) mode=backup; only=TestRestore ;;
    --large) backup_size=1000 ;;
    --real-lease) options+=(-real-lease) ;;
    --sqlite) engines=sqlite ;;
    --postgres) engines=postgres ;;
    --outage) mode=outage ;;
    --access) mode=access ;;
    --without-access) options+=(-test.skip="$access_checks") ;;
    --calendar) mode=calendar ;;
    --indexers) mode=indexers ;;
    --alerts) mode=alerts ;;
    *) die "unknown argument: $argument" ;;
  esac
done

work="$(mktemp -d "${TMPDIR:-/tmp}/bloom-workers.XXXXXX")" || die "cannot create a temporary folder"
memory=""
trap 'rm -rf -- "$work" ${memory:+"$memory"}' EXIT
evidence="${EVIDENCE_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/bloom-evidence.XXXXXX")}"
if [ -z "$evidence" ] || ! mkdir -p "$evidence"; then die "cannot create the evidence folder"; fi
evidence="$(realpath -- "$evidence")"

# The driver stops Bloom and the container itself when it gets the signal.
interrupted() {
  if [ -n "$driver" ]; then
    kill -TERM "$driver" 2>/dev/null
    wait "$driver"
  fi
  exit 130
}
trap interrupted INT TERM HUP

# Builds this version with one more migration. It adds a table and a column, and it
# takes a few seconds, so that a check can stop it halfway.
build_later() {
  local migrations="$work/later/internal/db/migrations"
  mkdir "$work/later" || die "cannot create a folder"
  (cd "$repo" && git ls-files -z --cached --others --exclude-standard | tar -c --null --ignore-failed-read -T - 2>/dev/null) | tar -x -C "$work/later" || die "cannot copy this version"
  need_frontend
  cp -r "$repo/internal/api/web/dist" "$work/later/internal/api/web/" || die "cannot copy the frontend build"
  printf '%s\n' '-- +goose Up' 'CREATE TABLE later_things (id TEXT PRIMARY KEY NOT NULL) STRICT;' 'ALTER TABLE accounts ADD COLUMN later TEXT;' \
    "INSERT INTO later_things WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 6000000) SELECT 'made' FROM n WHERE i = 1;" \
    '-- +goose Down' 'DROP TABLE later_things;' >"$migrations/sqlite/00999_later.sql"
  printf '%s\n' '-- +goose Up' 'CREATE TABLE later_things (id TEXT PRIMARY KEY NOT NULL);' 'ALTER TABLE accounts ADD COLUMN later TEXT;' \
    "INSERT INTO later_things SELECT 'made' FROM pg_sleep(3);" \
    '-- +goose Down' 'DROP TABLE later_things;' >"$migrations/postgres/00999_later.sql"
  sed -i 's/^var backupTables = \[\]string{/&\n\t"later_things",/' "$work/later/internal/db/backup.go"
  (cd "$work/later" && CGO_ENABLED=0 go build -o "$work/bloom-later" ./cmd/bloom) || die "the later version did not build"
  options+=(-later "$work/bloom-later")
}

need_frontend() {
  local problem
  problem="$("$repo/scripts/check-web-build.sh" 2>&1)" || die "$problem"
}

bin="${BLOOM_BIN:-}"
if [ -n "$bin" ]; then
  bin="$(realpath -e -- "$bin")" || die "BLOOM_BIN does not exist"
else
  need_frontend
  bin="$work/bloom"
  (cd "$repo" && CGO_ENABLED=0 go build -o "$bin" ./cmd/bloom) || die "the build failed"
fi

# The pages need a real browser. The last one is where Playwright keeps its own.
find_browser() {
  local candidate
  for candidate in "${CHROME:-}" google-chrome chromium chromium-browser \
    "$HOME"/.cache/ms-playwright/chromium_headless_shell-*/*/chrome-headless-shell; do
    if [ -n "$candidate" ] && command -v "$candidate"; then return; fi
  done
}

# Builds the older version with its own frontend. The packages of this checkout
# serve when the lockfile is the same.
build_base() {
  # A shallow clone, as in CI, does not have the older commit.
  git -C "$repo" cat-file -e "$base_commit^{commit}" 2>/dev/null ||
    git -C "$repo" fetch -q --no-tags --depth=1 origin "$base_commit" || die "cannot get the commit $base_commit"
  mkdir "$work/base" || die "cannot create a folder"
  git -C "$repo" archive "$base_commit" | tar -x -C "$work/base" || die "cannot read $base_commit"
  if [ -d "$repo/web/node_modules" ] && cmp -s "$repo/web/package-lock.json" "$work/base/web/package-lock.json"; then
    ln -s "$repo/web/node_modules" "$work/base/web/node_modules"
  else
    (cd "$work/base/web" && npm ci --no-audit --no-fund) >"$evidence/base-frontend.log" 2>&1 || die "no packages for the older frontend"
  fi
  (cd "$work/base/web" && npm run build) >>"$evidence/base-frontend.log" 2>&1 || die "the older frontend did not build"
  base="$work/bloom-base"
  (cd "$work/base" && CGO_ENABLED=0 go build -o "$base" ./cmd/bloom) || die "the older version did not build"
}

# The checks share the stand-ins with the calls of Bloom, so find races where a C
# compiler allows it. The SQLite library is too slow with it, as in `make race`.
race=()
# A gigabyte of records is too slow with it. --upgrade checks the same code with it.
if [ "$mode" != backup ] && command -v "${CC:-gcc}" >/dev/null; then race=(-race "-gcflags=modernc.org/sqlite/lib=-race=false"); fi
(cd "$repo" && go test -c -tags=runtime "${race[@]}" -o "$work/driver" ./test/runtime) || die "the driver did not build"

address="${STANDIN_ADDRESS:-$(ip -4 -o addr show docker0 2>/dev/null | awk '{sub("/.*", "", $4); print $4; exit}')}"
[ -n "$address" ] || die "no Docker bridge; set STANDIN_ADDRESS to a private address of this machine"

# Some checks measure how fast Bloom answers, and each sign-in waits for the disk. The disk of
# a CI runner can keep even a small write waiting, so the databases are in memory. A backup
# writes whole databases, and nobody waits for it: that one stays on the disk.
if [ "$mode" != backup ]; then
  free="$(df --output=avail -k /dev/shm 2>/dev/null | tail -1)"
  if [ "${free:-0}" -ge 2097152 ] && memory="$(mktemp -d /dev/shm/bloom-workers.XXXXXX)"; then
    options+=(-memory "$memory")
  else
    echo "verify-workers: no 2 GB free in /dev/shm, so the databases are on the disk" >&2
  fi
fi

# The calendar and the pages of an upgrade are read in a browser.
if [ "$mode" = workers ] || [ "$mode" = upgrade ]; then
  browser="$(find_browser)"
  [ -n "$browser" ] || die "no Chrome for the pages; set CHROME"
  options+=(-browser "$browser")
fi
if [ "${REPEAT_SYNC:-}" = yes ]; then options+=(-repeat-sync); fi
case "$mode" in
  workers) options+=(-outage=1s) ;;
  outage) options+=(-outage=2m -test.run=TestOutage) ;;
  indexers) options+=(-module-off=10m '-test.run=TestIndexers|TestDownloadClients|TestBotChecks') ;;
  alerts) options+=(-search-alerts -test.run=TestSearchAlerts) ;;
  access) options+=(-test.run="$access_checks") ;;
  calendar) options+=(-many-titles -test.run=TestCalendar) ;;
esac
if [ "$mode" = backup ]; then options+=("-backup-size=$backup_size" "-test.run=${only:-TestBackup|TestRestore}"); fi
if [ "$mode" = upgrade ]; then options+=(-test.skip=TestBackup); fi # --backup has it.
if [ "$mode" = upgrade ] || [ "$mode" = backup ]; then
  base="${BASE_BIN:-}"
  if [ "$mode" = backup ]; then build_later; fi
  if [ -n "$base" ]; then
    base="$(realpath -e -- "$base")" || die "BASE_BIN does not exist"
  else
    build_base
  fi
  git -C "$repo" cat-file -e "$base_commit^{commit}" 2>/dev/null || die "no commit $base_commit for the routes and the pages of BASE_BIN"
  git -C "$repo" show "$base_commit:api/openapi.yaml" >"$work/openapi.yaml" || die "no API contract in $base_commit"
  # Since #251, a version settles an interrupted signup without the operator.
  if git -C "$repo" grep -q InviteReservationError "$base_commit" -- internal/core; then options+=(-older-settles); fi
  git -C "$repo" show "$base_commit:web/src/app/router.tsx" >"$work/router.txt" || die "no pages in $base_commit"
  options+=(-older "$base" -router "$work/router.txt" -routes "$work/openapi.yaml")
fi

: >"$evidence/results.tsv"
# The checks mostly wait, so they all run at once. The driver has its own time limit.
TMPDIR="$work" "$work/driver" -test.parallel=64 -test.timeout=0 -binary "$bin" -address "$address" \
  -repo "$repo" -evidence "$evidence" -engines "$engines" "${options[@]}" &
driver=$!
wait "$driver"
status=$?
driver=""
only=""
echo "evidence: $evidence"
exit "$status"
