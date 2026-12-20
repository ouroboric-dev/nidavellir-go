#!/bin/bash
# From helheim-go a964eba (devcontainer/checks/go-unit.sh), in module mode.
# Rung 2, the tests: every test of the leaf, with the race detector, none cached. (go-tdd.sh is the other
# half of the rung: it shows the new tests fail on the parent commit.)
#
# The scoped form (scoped checks design, section 5.1): with YGG_CHECK_SCOPE=changed the script does less, and says so
# in its first line. Unset, empty or "full" it is the whole-suite check above, with the output it always had. Any other
# value fails the check. The scoped form
#   1. compiles every test binary of the leaf without running a test, which catches a change that breaks a package it
#      does not touch;
#   2. runs, with the race detector and no cache, the tests the work added or changed since the leaf's main
#      (lib/changedtests.go names them), and the whole package of a test file that changed outside its tests;
#   3. runs whole every package that .ygg/unit-guards lists, one package path per line, relative to the leaf, with
#      blank lines and "#" comments allowed: a guard is a package whose tests read other packages' files.
# A change with no Go file passes on the compile and the guards.
set -euo pipefail
# The tools are found in the image's root-owned folders only, never in one the agent can write (/go/bin).
export PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"
# The leaf is a Go module of its own, pinned by version by its siblings: a go.work above it changes nothing.
export GOWORK=off
# shellcheck source-path=SCRIPTDIR source=lib/result.sh
. "$(dirname "$0")/lib/result.sh"
ygg_start unit
scope="${YGG_CHECK_SCOPE:-full}"
case "$scope" in
full | changed) ;;
*)
  ygg_stage none policy "unit: YGG_CHECK_SCOPE is \"$scope\", which is neither changed nor full"
  echo "unit: YGG_CHECK_SCOPE is \"$scope\", which is neither changed nor full"
  exit 1
  ;;
esac
# The module cache is kept between runs and the agent can write it. A dependency edited there (an init that
# exits 0 makes a failing test report ok) is caught: the cache must match go.sum, which the diff shows.
{ go mod download && go mod verify; } >/dev/null 2>&1 || {
  ygg_stage none policy "the module cache does not match go.sum, a dependency in it was changed"
  echo "the module cache does not match go.sum, a dependency in it was changed:"
  go mod verify 2>&1 || go mod download 2>&1 || true
  exit 1
}
if [ "$scope" = full ]; then
  if ygg_typed; then
    rc=0
    go test -race -count=1 -json ./... >"$YGG_TMP/test.json" || rc=$?
    ygg_render_test_json "$YGG_TMP/test.json"
    ygg_tool_stage go-test-json build "go test wrote no report; see the log" "$YGG_TMP/test.json"
    exit "$rc"
  fi
  go test -race -count=1 ./...
  exit $?
fi

# The scoped form. Run in the leaf's top folder, on the run branch; main is where the task started from.
checks_dir="$(cd "$(dirname "$0")" && pwd)"
base="$(git merge-base HEAD refs/heads/main 2>/dev/null)" || {
  ygg_stage none policy "unit: this leaf has no main to compare with"
  echo "unit: this leaf has no main to compare with"
  exit 1
}
echo "unit: scope changed: compile every test binary, the tests the work changed since main, the guard packages"
rc=0
: >"$YGG_TMP/test.json"
# go_test ARGS...: one go test, whose report is kept when the result is typed.
go_test() {
  if ygg_typed; then
    go test -json "$@" >>"$YGG_TMP/test.json" || rc=1
  else
    go test "$@" || rc=1
  fi
}
finish() {
  if ygg_typed; then
    ygg_render_test_json "$YGG_TMP/test.json"
    ygg_tool_stage go-test-json build "go test wrote no report; see the log" "$YGG_TMP/test.json"
  fi
  exit "$rc"
}

# 1. Every test binary compiles. A test that runs nothing here is the point: -run '^$' matches none.
go_test -count=1 -run '^$' ./...
if [ "$rc" -ne 0 ]; then
  finish
fi

# 2. The tests the work changed, by package. "*" says the package runs whole.
declare -A whole=() named=()
mapfile -t files < <(git diff --no-renames --name-only --diff-filter=d "$base" HEAD -- '*_test.go')
if [ "${#files[@]}" -gt 0 ]; then
  while IFS=$'\t' read -r dir name; do
    [ -n "$dir" ] || continue
    if [ "$name" = "*" ]; then
      whole["$dir"]=1
    else
      named["$dir"]="${named["$dir"]:+${named["$dir"]}|}$name"
    fi
  done < <(go run "$checks_dir/lib/changedtests.go" "$base" "${files[@]}")
fi

# 3. The guard packages, whole.
if [ -f .ygg/unit-guards ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line%%#*}"
    line="$(printf '%s' "$line" | tr -d '[:space:]')"
    [ -n "$line" ] || continue
    line="${line#./}"
    case "$line" in
    /* | .. | ../* | */.. | */../*)
      echo "unit: .ygg/unit-guards lists $line, which is not a path inside the leaf"
      ygg_stage none policy "unit: .ygg/unit-guards lists $line, which is not a path inside the leaf"
      rc=1
      continue
      ;;
    esac
    if [ ! -d "$line" ]; then
      echo "unit: .ygg/unit-guards lists $line, which is not a folder of the leaf"
      ygg_stage none policy "unit: .ygg/unit-guards lists $line, which is not a folder of the leaf"
      rc=1
      continue
    fi
    whole["$line"]=1
  done <.ygg/unit-guards
  # A bad guard line is a policy failure, and finish would put the test report over its message.
  if [ "$rc" -ne 0 ]; then
    exit 1
  fi
fi

dirs=()
for d in "${!whole[@]}" "${!named[@]}"; do dirs+=("$d"); done
if [ "${#dirs[@]}" -gt 0 ]; then
  mapfile -t dirs < <(printf '%s\n' "${dirs[@]}" | sort -u)
fi
for d in "${dirs[@]}"; do
  pkg="./$d"
  [ "$d" = "." ] && pkg="."
  if [ -n "${whole["$d"]:-}" ]; then
    go_test -race -count=1 "$pkg"
  else
    go_test -race -count=1 -run "^(${named["$d"]})\$" "$pkg"
  fi
done
finish
