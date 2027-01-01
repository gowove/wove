#!/usr/bin/env bash
# Checks statement coverage per layer: 90% for the contract and the engine, 80%
# for the adapters (testing.md in gowove/framework-design).
set -euo pipefail
status=0
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
check() {
  local pattern="$1" minimum="$2" name="$3"
  if [ -z "$(go list "$pattern" 2>/dev/null)" ]; then
    echo "$name: no packages yet"
    return 0
  fi
  go test -race -coverpkg="$pattern" -coverprofile="$tmp/$name.out" ./... > /dev/null
  local total
  total="$(go tool cover -func="$tmp/$name.out" | awk '/^total:/ {sub("%", "", $NF); print $NF}')"
  echo "$name: $total% (minimum $minimum%)"
  if awk -v t="$total" -v m="$minimum" 'BEGIN {exit !(t < m)}'; then
    echo "::error::$name coverage $total% is below $minimum%"
    status=1
  fi
}
check ./contract/... 90 contract
check ./engine/... 90 engine
check ./adapter/... 80 adapters
exit "$status"
