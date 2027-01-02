#!/usr/bin/env bash
# Checks statement coverage per layer: 90% for the contract and the engine, 80%
# for everything else (testing.md in gowove/framework-design).
#
# The tests run once, with coverage for every package; each layer's total is
# then read from that one profile.
#
# The conformance suites (contract/conformance) aren't counted: they're test
# code, and their failure branches only run when an implementation breaks the
# contract. They're checked by running them against deliberately broken
# implementations instead. Neither is internal/depcheck, which is a test.
set -euo pipefail
status=0
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
module="$(go list -m)"
pkgs="$(go list ./... | grep -vE '/contract/conformance$|/internal/depcheck$' | paste -sd, -)"
if ! go test -race -coverpkg="$pkgs" -coverprofile="$tmp/all.out" ./... > "$tmp/test.log" 2>&1; then
  cat "$tmp/test.log"
  exit 1
fi
check() {
  local prefix="$1" minimum="$2" name="$3"
  { head -1 "$tmp/all.out"; grep -E "^$module/($prefix)[/.]" "$tmp/all.out" || true; } > "$tmp/$name.out"
  if [ "$(wc -l < "$tmp/$name.out")" -le 1 ]; then
    echo "$name: no packages yet"
    return 0
  fi
  local total
  total="$(go tool cover -func="$tmp/$name.out" | awk '/^total:/ {sub("%", "", $NF); print $NF}')"
  echo "$name: $total% (minimum $minimum%)"
  if awk -v t="$total" -v m="$minimum" 'BEGIN {exit !(t < m)}'; then
    echo "::error::$name coverage $total% is below $minimum%"
    status=1
  fi
}
check contract 90 contract
check engine 90 engine
check adapter 80 adapters
check 'framework|cmd|wovetest|embedded' 80 framework
exit "$status"
