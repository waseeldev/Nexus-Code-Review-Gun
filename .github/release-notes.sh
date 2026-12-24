#!/usr/bin/env bash
# Prints CHANGELOG.md's part for a version, for release.yml. Fails when the
# version isn't there or isn't the one in internal/version.
set -euo pipefail
version=$1
if ! grep -qF "Version = \"$version\"" internal/version/version.go; then
  echo "::error::internal/version/version.go does not say $version" >&2
  exit 1
fi
notes=$(tr -d '\r' < CHANGELOG.md | awk -v v="$version" '
  /^## / { on = index($0, "## [" v "]") == 1 || index($0, "## " v " ") == 1; next }
  on')
if [ -z "${notes//[[:space:]]/}" ]; then
  echo "::error::CHANGELOG.md has no part for $version" >&2
  exit 1
fi
printf '%s\n' "$notes"
