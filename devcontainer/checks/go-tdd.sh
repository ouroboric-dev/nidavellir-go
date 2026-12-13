#!/bin/bash
# From helheim-go a964eba (devcontainer/checks/go-tdd.sh), without the API parts (no generated code is exempt, no
# test needs a service), in module mode.
# The TDD check, the other half of rung 2 (spec §9.5): the tests a change adds or changes MUST fail on the
# commit it started from. It builds that commit in a folder of its own, puts the change's test files on it,
# and runs their packages: they have to fail (a test of code that is not there yet fails to compile, which
# counts). A change to Go code without a new or changed test is refused. No Go file is exempt: a "Code generated"
# header proves nothing, the agent can write one. Run in the leaf's top folder, on the run branch; main is where the
# task started from.
set -euo pipefail
# The tools are found in the image's root-owned folders only, never in one the agent can write (/go/bin).
export PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"
# The leaf is a Go module of its own, pinned by version by its siblings: a go.work above it changes nothing.
export GOWORK=off
# shellcheck source-path=SCRIPTDIR source=lib/result.sh
. "$(dirname "$0")/lib/result.sh"
ygg_start tdd
# The module cache is kept between runs and the agent can write it. A dependency edited there (an init that
# exits 0 makes a failing test report ok) is caught: the cache must match go.sum, which the diff shows.
{ go mod download && go mod verify; } >/dev/null 2>&1 || {
  ygg_stage none policy "the module cache does not match go.sum, a dependency in it was changed"
  echo "the module cache does not match go.sum, a dependency in it was changed:"
  go mod verify 2>&1 || go mod download 2>&1 || true
  exit 1
}
base="$(git merge-base HEAD refs/heads/main)" || {
  ygg_stage none policy "tdd: this leaf has no main to compare with"
  echo "tdd: this leaf has no main to compare with"
  exit 1
}

tests=() code=()
while IFS= read -r f; do
  [ -f "$f" ] || continue
  tests+=("$f")
done < <(git diff --no-renames --name-only --diff-filter=d "$base" HEAD -- '*_test.go')
while IFS= read -r f; do
  [ -f "$f" ] || continue
  code+=("$f")
done < <(git diff --no-renames --name-only --diff-filter=d "$base" HEAD -- '*.go' ':!*_test.go')

if [ ${#tests[@]} -eq 0 ]; then
  if [ ${#code[@]} -gt 0 ]; then
    pairs=()
    for f in "${code[@]}"; do pairs+=(policy "$f changed without a new or changed test: write the test first, see it fail, then write the code"); done
    ygg_stage none "${pairs[@]}"
    echo "tdd: Go code changed without a new or changed test:"
    printf '  %s\n' "${code[@]}"
    echo "Write the test first, see it fail, then write the code."
    exit 1
  fi
  echo "tdd: no Go code changed"
  exit 0
fi

parent="$(mktemp -d "$YGG_TMP/parent.XXXXXX")"
git archive "$base" | tar -x -C "$parent"
for f in "${tests[@]}"; do
  mkdir -p "$parent/$(dirname "$f")"
  cp -- "$f" "$parent/$f"
done
pkgs="$(printf '%s\n' "${tests[@]}" | xargs -n1 dirname | sort -u | sed 's|^\([^.]\)|./\1|; s|^\.$|./.|')"
log="$parent/.tdd.log"
# shellcheck disable=SC2086 # the packages are words
if (cd "$parent" && go test -count=1 $pkgs) >"$log" 2>&1; then
  pairs=()
  for f in "${tests[@]}"; do pairs+=(policy "$f passes on the commit the task started from, so it tests nothing new: a test of new behaviour fails before the code for it exists"); done
  ygg_stage none "${pairs[@]}"
  echo "tdd: the new tests pass on the commit the task started from, so they test nothing new:"
  printf '  %s\n' "${tests[@]}"
  echo "A test of new behaviour fails before the code for it exists. Change the tests so they do."
  exit 1
fi
echo "tdd: the new tests fail on the commit the task started from, as they must:"
printf '  %s\n' "${tests[@]}"
tail -n 12 "$log"
