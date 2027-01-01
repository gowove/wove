#!/usr/bin/env bash
# Runs every fuzz target in the module for a short time (FUZZTIME, default 15s).
# Crashers go to testdata/fuzz and fail the run, so they can be committed as
# regression tests.
set -euo pipefail
fuzztime="${FUZZTIME:-15s}"
found=0
while IFS= read -r file; do
  dir="$(dirname "$file")"
  while IFS= read -r target; do
    found=1
    echo "::group::$dir $target"
    go test -run='^$' -fuzz="^${target}\$" -fuzztime="$fuzztime" "./$dir"
    echo "::endgroup::"
  done < <(grep -oE '^func (Fuzz[A-Za-z0-9_]+)' "$file" | awk '{print $2}')
done < <(grep -rl --include='*_test.go' -E '^func Fuzz' . || true)
if [ "$found" = 0 ]; then echo "No fuzz targets yet."; fi
