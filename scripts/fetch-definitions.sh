#!/usr/bin/env bash
# Downloads the public set of site definitions that `make definitions-report` counts.
# Usage: scripts/fetch-definitions.sh <file.zip>
#
# The set has no declared license, so nothing of it is kept in this repository or in
# the image. An existing file is used again. The report checks the SHA-256 of the files
# in it, so a changed or damaged archive is never counted.
set -euo pipefail

commit=ed76c8a33982323ed26881b330c68d103a95b83d
target=${1:?name the file to write}

if [[ -s $target ]]; then
	echo "fetch-definitions: $target is there, no download"
	exit 0
fi
mkdir -p "$(dirname "$target")"
partial=$(mktemp "$target.XXXXXX")
trap 'rm -f "$partial"' EXIT
curl --fail --silent --show-error --location --proto '=https' --max-time 60 --retry 3 --retry-delay 5 \
	--max-filesize 10000000 --output "$partial" \
	"https://github.com/Prowlarr/Indexers/archive/$commit.zip"
mv "$partial" "$target"
echo "fetch-definitions: downloaded $target"
