#!/usr/bin/env bash
# Compares benchmarks between two commits on the same machine, alternating
# them, and prints benchstat's comparison (decision 0016: side by side,
# reported as ratios). Fails if any benchmark's median time is more than
# SLOWDOWN_BUDGET percent slower on HEAD (decision 0053: 10%).
# Usage: scripts/bench-compare.sh BASE HEAD [ROUNDS]
set -euo pipefail
base="$1"; head="$2"; rounds="${3:-5}"
budget="${SLOWDOWN_BUDGET:-10}"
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

# The median ns/op of each benchmark, per side.
medians() {
  awk '/^Benchmark/ { for (i = 3; i <= NF; i++) if ($(i+1) == "ns/op") print $1, $i }' "$1" |
    sort -k1,1 -k2,2g |
    awk '{ v[$1] = v[$1] " " $2 } END { for (k in v) { n = split(v[k], a, " "); m = (n % 2) ? a[(n+1)/2] : (a[n/2] + a[n/2+1]) / 2; print k, m } }' |
    sort
}
medians "$work/base.txt" > "$work/base.med"
medians "$work/head.txt" > "$work/head.med"
echo
echo "Slowdown budget: at most ${budget}% on any benchmark (decision 0053)."
if ! join "$work/base.med" "$work/head.med" |
  awk -v budget="$budget" '
    { ratio = $3 / $2; pct = (ratio - 1) * 100
      printf "%-40s %+7.1f%%%s\n", $1, pct, (pct > budget ? "  over budget" : "")
      if (pct > budget) over = 1 }
    END { exit over }'; then
  echo "::error::A benchmark is more than ${budget}% slower than on the base branch (decision 0053)."
  exit 1
fi
