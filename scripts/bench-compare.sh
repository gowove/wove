#!/usr/bin/env bash
# Compares benchmarks between two commits on the same machine, alternating
# them, and prints benchstat's comparison (decision 0016: side by side,
# reported as ratios). Usage: scripts/bench-compare.sh BASE HEAD [ROUNDS]
set -euo pipefail
base="$1"; head="$2"; rounds="${3:-5}"
work="$(mktemp -d)"
trap 'git worktree remove --force "$work/base" 2>/dev/null; git worktree remove --force "$work/head" 2>/dev/null; rm -rf "$work"' EXIT
git worktree add -q --detach "$work/base" "$base"
git worktree add -q --detach "$work/head" "$head"
for i in $(seq 1 "$rounds"); do
  for side in base head; do
    (cd "$work/$side" && go test -run='^$' -bench=. -benchmem -count=1 ./... 2>/dev/null | grep -E '^(Benchmark|goos|goarch|pkg|cpu)') >> "$work/$side.txt" || true
  done
done
go run golang.org/x/perf/cmd/benchstat@v0.0.0-20261209194708-331cfee220ce base="$work/base.txt" head="$work/head.txt"
