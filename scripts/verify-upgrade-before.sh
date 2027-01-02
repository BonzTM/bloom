#!/usr/bin/env bash
# Checks the upgrade from the version directly before a change, and the step back to it.
# `make verify-upgrade` starts from an old version, where the tables of the last weeks do
# not exist yet. Only a change to a migration needs this run too. Without one, it says so.
#
# Usage: scripts/verify-upgrade-before.sh [<branch>]
#   <branch>   what the change goes into (default: origin/main). The version before is the
#              merge base with it. For a stacked pull request, name the branch below.
#   CHECK=<command>   the check to run (default: scripts/verify-workers.sh --upgrade). It gets
#              the version before in BASE_COMMIT, and builds it with its own web app.
#
# Exit 0: no migration changed, or the check passed. Anything else is a failure, also a
# version before that cannot be found.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
branch="${1:-origin/main}"
die() { echo "verify-upgrade-before: $*" >&2; exit 2; }

before="$(git merge-base HEAD "$branch")" || die "HEAD and $branch have no common commit, so there is no version before"
[ "$before" != "$(git rev-parse HEAD)" ] || die "$branch has this commit already, so there is no change to check"
# Without renames, a migration with a new number counts as a change.
changed="$(git diff --no-renames --name-only "$before" HEAD -- internal/db/migrations)" || die "cannot compare with $before"
if [ -z "$changed" ]; then
  echo "verify-upgrade-before: no migration changed since $before, so there is no second run"
  exit 0
fi
echo "verify-upgrade-before: the older version is $before, because these changed:"
echo "$changed"
export BASE_COMMIT="$before"
read -ra check <<<"${CHECK:-scripts/verify-workers.sh --upgrade}"
exec "${check[@]}"
