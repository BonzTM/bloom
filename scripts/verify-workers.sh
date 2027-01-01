#!/usr/bin/env bash
# Builds bloom, starts it against stand-ins for the outside services, and shows
# that each kind of background work goes on. Runs on SQLite and on a disposable
# PostgreSQL container at the same time.
#
# At the same time, a download manager stops, once by refusing connections and once by
# never answering. The outage ends when its checks are done, after about a minute.
#
# Usage: scripts/verify-workers.sh [--sqlite | --postgres]   check only that database
#   --outage                  check only the outage, for the 2 minutes of AC-3 in spec 0002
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
driver=""
options=(-outage=1s)

die() { echo "verify-workers: $*" >&2; exit 2; }

for argument in "$@"; do
  case "$argument" in
    --sqlite) engines=sqlite ;;
    --postgres) engines=postgres ;;
    --outage) options=(-outage=2m -test.run=TestOutage) ;;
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

bin="${BLOOM_BIN:-}"
if [ -n "$bin" ]; then
  bin="$(realpath -e -- "$bin")" || die "BLOOM_BIN does not exist"
else
  [ -f "$repo/internal/api/web/dist/index.html" ] || die "no frontend build; run: make web-ci web-build"
  bin="$work/bloom"
  (cd "$repo" && CGO_ENABLED=0 go build -o "$bin" ./cmd/bloom) || die "the build failed"
fi
(cd "$repo" && go test -c -tags=runtime -o "$work/driver" ./test/runtime) || die "the driver did not build"

address="${STANDIN_ADDRESS:-$(ip -4 -o addr show docker0 2>/dev/null | awk '{sub("/.*", "", $4); print $4; exit}')}"
[ -n "$address" ] || die "no Docker bridge; set STANDIN_ADDRESS to a private address of this machine"

if [ "${REPEAT_SYNC:-}" = yes ]; then options+=(-repeat-sync); fi

: >"$evidence/results.tsv"
# The checks mostly wait, so they all run at once. The driver has its own time limit.
TMPDIR="$work" "$work/driver" -test.parallel=64 -test.timeout=0 -binary "$bin" -address "$address" \
  -repo "$repo" -evidence "$evidence" -engines "$engines" "${options[@]}" &
driver=$!
wait "$driver"
status=$?
driver=""
echo "evidence: $evidence"
exit "$status"
