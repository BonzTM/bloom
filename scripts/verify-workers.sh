#!/usr/bin/env bash
# Builds bloom, starts it against stand-ins for the outside services, and shows
# that each kind of background work goes on. Runs on SQLite and on a disposable
# PostgreSQL container at the same time.
#
# Usage: scripts/verify-workers.sh [--upgrade] [--sqlite | --postgres]
#   --upgrade                 check the upgrade from an older version, not the workers
#   --sqlite, --postgres      check only that database
#   BASE_BIN=<path>           the older version (default: a build of BASE_COMMIT)
#   BASE_COMMIT=<commit>      the older version to build, and the routes of BASE_BIN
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
upgrade=no
base_commit="${BASE_COMMIT:-b0d19a3b90bd842a11369248fe9d1caebf40e85c}"
driver=""

die() { echo "verify-workers: $*" >&2; exit 2; }

for argument in "$@"; do
  case "$argument" in
    --upgrade) upgrade=yes ;;
    --sqlite) engines=sqlite ;;
    --postgres) engines=postgres ;;
    *) die "unknown argument: $argument" ;;
  esac
done

work="$(mktemp -d "${TMPDIR:-/tmp}/bloom-workers.XXXXXX")" || die "cannot create a temporary folder"
trap 'rm -rf -- "$work"' EXIT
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

need_frontend() {
  [ -f "$repo/internal/api/web/dist/index.html" ] || die "no frontend build; run: make web-ci web-build"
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

# The older version gets the frontend of this checkout, because building its own takes long.
build_base() {
  need_frontend
  # A shallow clone, as in CI, does not have the older commit.
  git -C "$repo" cat-file -e "$base_commit^{commit}" 2>/dev/null ||
    git -C "$repo" fetch -q --no-tags --depth=1 origin "$base_commit" || die "cannot get the commit $base_commit"
  mkdir "$work/base" || die "cannot create a folder"
  git -C "$repo" archive "$base_commit" | tar -x -C "$work/base" || die "cannot read $base_commit"
  cp -R "$repo/internal/api/web/dist/." "$work/base/internal/api/web/dist/" || die "cannot copy the frontend"
  base="$work/bloom-base"
  (cd "$work/base" && CGO_ENABLED=0 go build -o "$base" ./cmd/bloom) || die "the older version did not build"
}

(cd "$repo" && go test -c -tags=runtime -o "$work/driver" ./test/runtime) || die "the driver did not build"

address="${STANDIN_ADDRESS:-$(ip -4 -o addr show docker0 2>/dev/null | awk '{sub("/.*", "", $4); print $4; exit}')}"
[ -n "$address" ] || die "no Docker bridge; set STANDIN_ADDRESS to a private address of this machine"

options=()
if [ "${REPEAT_SYNC:-}" = yes ]; then options+=(-repeat-sync); fi
if [ "$upgrade" = yes ]; then
  base="${BASE_BIN:-}"
  if [ -n "$base" ]; then
    base="$(realpath -e -- "$base")" || die "BASE_BIN does not exist"
  else
    build_base
  fi
  git -C "$repo" cat-file -e "$base_commit^{commit}" 2>/dev/null || die "no commit $base_commit for the routes of BASE_BIN"
  git -C "$repo" show "$base_commit:internal/api/http/routes.go" >"$work/routes.txt" || die "no routes in $base_commit"
  browser="$(find_browser)"
  [ -n "$browser" ] || die "no Chrome for the pages; set CHROME"
  options+=(-older "$base" -source "$repo" -routes "$work/routes.txt" -browser "$browser")
fi

: >"$evidence/results.tsv"
# The checks mostly wait, so they all run at once. The driver has its own time limit.
TMPDIR="$work" "$work/driver" -test.parallel=64 -test.timeout=0 -binary "$bin" -address "$address" \
  -evidence "$evidence" -engines "$engines" "${options[@]}" &
driver=$!
wait "$driver"
status=$?
driver=""
echo "evidence: $evidence"
exit "$status"
