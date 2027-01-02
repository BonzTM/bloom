#!/usr/bin/env bash
# Refuses a frontend build that is missing or older than something it is made from. A
# binary with an old one looks as if pages had lost something.
#
# Usage: scripts/check-web-build.sh
#
# Git gives a file that it changes the time of now, so this also notices a switch to
# another commit. A folder counts too: it gets a new time when a file in it goes away.
#
# Exit 0: the build can be used. Exit 1: it cannot, and the output says why.
set -uo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.." || exit 1
hint="run: make web-ci web-build"
build=internal/api/web/dist/index.html
if [ ! -f "$build" ]; then
  echo "no frontend build; $hint"
  exit 1
fi

# All of web/ counts, so that a new input is not forgotten. What is left out serves only
# the tools and the tests. npm changes the time of web/ itself.
newer() {
  find web -mindepth 1 \( -name node_modules -o -name coverage \) -prune -o \
    ! -path 'web/README.md' ! -path 'web/Makefile' ! -path 'web/go.mod' ! -path 'web/.gitignore' ! -path 'web/.editorconfig' \
    ! -path 'web/.prettier*' ! -path 'web/eslint.config.mjs' ! -path 'web/jest.config.cjs' ! -path 'web/babel.config.cjs' \
    "$@" -newer "$build" -print -quit
}
if ! found="$(newer ! -type d)" || ! folder="$(newer -type d)"; then
  echo "cannot compare the frontend build with web/"
  exit 1
fi
if [ -n "$found$folder" ]; then
  echo "the frontend build is older than ${found:-$folder}; $hint"
  exit 1
fi
