#!/usr/bin/env bash
set -euo pipefail

# Compares the benchmarks of a commit with those of the working tree, uncommitted changes included.
# Usage: benchmark.sh [commit], which is HEAD by default

BASE="${1:-HEAD}"
ROUNDS=10
BENCHSTAT_VERSION=v0.0.0-20261209194708-331cfee220ce

cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/source"
git archive "$BASE" | tar -x -C "$tmp/source"

packages() { # the folders in $1 that have benchmarks
  (cd "$1" && { grep -rl --include='*_test.go' '^func Benchmark' . || true; } | xargs -n1 dirname | sort -u)
}

build() { # the benchmarks of side $1, whose source is in $2
  mkdir "$tmp/$1"
  local list
  list="$(packages "$2")"
  [ -n "$list" ] || return 0
  # shellcheck disable=SC2086 # one argument for each package
  (cd "$2" && go test -c -o "$tmp/$1/" $list) >"$tmp/build.log" 2>&1 || { cat "$tmp/build.log" >&2; exit 1; }
}

run() { # all benchmarks of side $1 once, in their own folders because they read files from there
  local pkg
  for pkg in $(packages "$2"); do
    (cd "$2/$pkg" && "$tmp/$1/$(basename "$pkg").test" -test.run '^$' -test.bench . -test.benchtime 100ms) >>"$tmp/$1.txt" 2>&1 ||
      { tail -n 30 "$tmp/$1.txt" >&2; exit 1; }
  done
}

build before "$tmp/source"
build after .
touch "$tmp/before.txt" "$tmp/after.txt"
[ -n "$(ls "$tmp/before")" ] || echo "$BASE has no benchmarks, so there is nothing to compare with yet."

# The sides take turns, so that a computer that gets slower or faster meanwhile affects both alike
for ((i = 1; i <= ROUNDS; i++)); do
  echo "Round $i of $ROUNDS" >&2
  if ((i % 2)); then
    run before "$tmp/source"
    run after .
  else
    run after .
    run before "$tmp/source"
  fi
done

go run "golang.org/x/perf/cmd/benchstat@$BENCHSTAT_VERSION" "before=$tmp/before.txt" "after=$tmp/after.txt"
