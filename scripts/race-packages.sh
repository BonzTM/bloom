#!/usr/bin/env bash
# Prints the packages of one part of the race tests. CI gives each part a machine of its own.
# Usage: scripts/race-packages.sh db|runtime|others
#
# "others" is every package that is not a part of its own, so a new package needs no line
# here. test/scripts/race_packages_test.go compares the parts of CI with all packages.
set -euo pipefail
cd "$(dirname "$0")/.."

case "${1:-}" in
  db) go list ./internal/db ;;
  runtime) go list ./internal/runtime ;;
  others)
    named="$(go list ./internal/db ./internal/runtime)"
    all="$(go list ./...)"
    grep -vxF -e "$named" <<<"$all"
    ;;
  *)
    echo "usage: $0 db|runtime|others" >&2
    exit 2
    ;;
esac
