#!/bin/bash
# The acceptance check of a Go tool leaf (change graph spec §3.8), new in nidavellir-go. A pointer move runs it on the
# acceptance stack, at the root of the project's snapshot: every leaf the project lists in .gitmodules whose folder
# holds a go.mod (an unlisted submodule is an empty folder in the snapshot, a leaf of another realm has no go.mod) is
# built and vetted as a Go module of its own, `GOWORK=off go build ./...` and `GOWORK=off go vet ./...`, so a go.work
# at the root changes nothing: a leaf pins its siblings by version. Every leaf is checked; the typed result has one
# failure for each leaf that fails, naming the leaf, the step and the first error. It fails closed: no .gitmodules,
# a listed path that leaves the snapshot, or no listed Go leaf at all is a failure, never a pass that checked nothing.
set -euo pipefail
# The tools are found in the image's root-owned folders only, never in one the agent can write (/go/bin).
export PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"
# Each leaf is a Go module of its own, pinned by version by its siblings: a go.work above it changes nothing.
export GOWORK=off
# shellcheck source-path=SCRIPTDIR source=lib/result.sh
. "$(dirname "$0")/lib/result.sh"
ygg_start accept

refuse() {
  ygg_stage none build "accept: $1"
  echo "accept: $1"
  exit 1
}

[ -f .gitmodules ] || refuse "the snapshot has no .gitmodules, so it lists no leaf to build"
listed="$YGG_TMP/paths"
# git config exits 1 when no key matches (a .gitmodules that lists no path), and higher when it cannot read the file.
rc=0
git config -f .gitmodules --get-regexp '\.path$' >"$listed" || rc=$?
[ "$rc" -le 1 ] || refuse "git could not read the leaf paths of .gitmodules (exit $rc)"
root="$(pwd -P)"

leaves=()
while read -r _ path; do
  # A listed path is a folder of the snapshot: not absolute, and no part of it is "..".
  case "/$path/" in
    //* | */../*) refuse ".gitmodules lists $path, a path outside the snapshot" ;;
  esac
  if [ -f "$path/go.mod" ]; then
    # Nor does it lead out through a link.
    real="$(cd "$path" && pwd -P)"
    case "$real/" in
      "$root"/*) ;;
      *) refuse "$path leads outside the snapshot, to $real" ;;
    esac
    leaves+=("$path")
  else
    echo "$path: no go.mod, skipped"
  fi
done <"$listed"
[ "${#leaves[@]}" -gt 0 ] || refuse "no listed leaf holds a go.mod, so there is nothing to build"

# first_error prints the first line of a log that is an error: not the "# package" line go prints before a package's
# errors, and not the go command's download notes.
first_error() {
  grep -v -e '^#' -e '^go: downloading ' -e '^[[:space:]]*$' "$1" | head -n 1 | cut -c 1-1000
}

pairs=()
for leaf in "${leaves[@]}"; do
  echo "== $leaf"
  log="$YGG_TMP/log"
  # The module cache can be kept between runs: it must match go.sum, which the leaf's history shows.
  if ! (cd "$leaf" && go mod download && go mod verify) >"$log" 2>&1; then
    cat "$log"
    pairs+=(policy "$leaf: the module cache does not match go.sum: $(first_error "$log")")
    continue
  fi
  for step in build vet; do
    if ! (cd "$leaf" && go "$step" ./...) >"$log" 2>&1; then
      cat "$log"
      err="$(first_error "$log")"
      pairs+=(build "$leaf: go $step: ${err:-go $step failed; see the log}")
      break
    fi
    cat "$log"
  done
done
if [ "${#pairs[@]}" -gt 0 ]; then
  ygg_stage none "${pairs[@]}"
  echo "accept: $((${#pairs[@]} / 2)) of ${#leaves[@]} Go leaves failed"
  exit 1
fi
echo "accept: ${#leaves[@]} Go leaves build and vet"
