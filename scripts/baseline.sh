#!/bin/bash
# The baseline of nidavellir-go (change graph spec §3.8): every rung of the ladder, in the realm's image, on the four
# engine leaves (engine/gungnir, odin, gleipnir and jormungandr) at the commits the umbrella records. It prints one
# line per leaf and rung, "PASS <leaf> <rung>" or "FAIL <leaf> <rung> (exit N)" with the end of the rung's log under
# it, then a count; it exits 0 only when every rung passed, 1 when one failed, 2 when it could not run. A rung that
# passed because there was nothing to check says so: "PASS <leaf> <rung> (nothing to check: no change)", and the
# count says how many of the PASS lines are that.
#
#   scripts/baseline.sh <yggdrasil umbrella>
#
# The umbrella is only read. Each leaf is taken at the commit the umbrella's HEAD records for it (git ls-tree), not
# at what its submodule has checked out, and its committed files are exported with git archive into a temp folder.
# Nothing is fetched: a recorded commit that the submodule's object store does not hold stops the baseline, before
# any container starts, and says so.
#
# The rungs and their scripts are the pack's: leaf.checks, each by the script pack.yaml names for it.
#
# How a rung runs on a leaf as it is: there is no task, so each exported leaf becomes a throwaway git repo with one
# commit on main and a branch "work" at the same commit, checked out. That is what the rungs ask of a leaf (a main
# that the task started from, the task's branch at HEAD), with an empty change:
#   - static, unit, deps, security and docs read the leaf's tree and run in full. static's protected-file and
#     generated-header steps compare the branch with main: with no change they find nothing, as they must.
#   - tdd checks the tests a change adds; with no change it says "tdd: no Go code changed" and passes. On a leaf as it
#     is, it checks nothing: no mode of the script can do more without a task, so its line says "nothing to check".
#
# Every rung runs in its own container of the image, as the user who runs this script (the sandbox runs the agent
# as the operator's own user, not root), with the leaf at /leaf and one module and build cache shared by all the
# rungs of this run, in the temp folder. HOME is an empty tmpfs at /home/ygg, the folder and mode the sandbox's work
# image gives it (gleipnir sandbox/config.go Home, sandbox/assets/Containerfile): never /tmp, the parent of every
# test's temp folder, which makes a test's own paths look like the home folder. The temp folder is bind-mounted, so it
# must be a path the engine sees under the same name: an engine in another machine or WSL distro (a podman machine)
# does not see this one's /tmp; give it a folder it does see, such as one under /mnt/wsl, with YGG_BASELINE_TMP.
#
# What this does not reproduce of the sandbox: egress is not enforced here. The rungs run on the engine's default
# network, with no egress filter, so a rung that needs a host outside pack.yaml's egress passes here and fails in the
# sandbox (backlog B-409). Nor does it apply the sandbox's cap-drop ALL or no-new-privileges, or put the leaf at
# /u/<path> with a gitfile: it is evidence that the image and the rungs run on the leaf, not a stand-in for the sandbox.
#
# Environment:
#   YGG_CONTAINER_ENGINE  podman or docker (default: podman when it is on PATH, else docker)
#   YGG_BASELINE_IMAGE    an image already built from devcontainer/; by default the script builds one
#   YGG_BASELINE_LOGS     a folder to keep each rung's full log in, as <leaf>-<rung>.log
#   YGG_BASELINE_TMP      the folder the temp folder is made in (default: $TMPDIR, else /tmp)
set -euo pipefail

# idle says whether the log $1 is that of a rung that passed with nothing to check: tdd, on a leaf with no change,
# exits 0 having checked nothing, and go-tdd.sh then prints exactly this line.
idle() { grep -qx 'tdd: no Go code changed' "$1"; }
# pass_line prints the PASS line of the rung $2 on the leaf $1, whose log is $3.
pass_line() {
  if idle "$3"; then
    echo "PASS $1 $2 (nothing to check: no change)"
  else
    echo "PASS $1 $2"
  fi
}
# Sourced (by the tests), the script only defines these functions.
if [ "${BASH_SOURCE[0]}" != "$0" ]; then return 0; fi

usage() {
  echo "usage: $0 <yggdrasil umbrella>" >&2
  exit 2
}
[ "$#" -eq 1 ] || usage
[ -d "$1" ] || usage
umbrella="$(cd "$1" && pwd -P)"
realm="$(cd "$(dirname "$0")/.." && pwd -P)"
leaves=(gungnir odin gleipnir jormungandr)

die() {
  echo "baseline: $*" >&2
  exit 2
}

# The ladder: leaf.checks of pack.yaml, the one inline list indented under leaf:, and each rung's one script, from
# the checks: block. A pack this cannot read stops the baseline: it never runs a ladder of its own.
pack="$realm/pack.yaml"
ladder="$(sed -n 's/^  checks: \[\(.*\)\]$/\1/p' "$pack" | tr -d ' ' | tr ',' ' ')"
[ -n "$ladder" ] || die "no leaf.checks in $pack"
read -r -a rungs <<<"$ladder"
declare -A scripts=()
echo "ladder: ${rungs[*]}"
for rung in "${rungs[@]}"; do
  s="$(sed -n "s|^  $rung: \[\(/opt/ygg/checks/[A-Za-z0-9._-]*\)\]\$|\1|p" "$pack")"
  if [ -z "$s" ] || [ "$(printf '%s\n' "$s" | wc -l)" -ne 1 ]; then
    die "pack.yaml names no one script for the rung $rung"
  fi
  scripts[$rung]="$s"
  echo "  $rung: $s"
done

# The commits, all checked before anything runs.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
declare -A commits=()
missing=0
for leaf in "${leaves[@]}"; do
  sub="$umbrella/engine/$leaf"
  c="$(git -C "$umbrella" ls-tree HEAD "engine/$leaf" | awk '$2 == "commit" { print $3 }')"
  if [ -z "$c" ]; then
    echo "engine/$leaf: the umbrella records no commit for it" >&2
    missing=1
    continue
  fi
  # git -C on a folder that is not a repo of its own (a submodule not checked out) would read the umbrella's.
  top="$(git -C "$sub" rev-parse --show-toplevel 2>/dev/null || true)"
  if [ "$top" != "$sub" ]; then
    echo "engine/$leaf: $sub is not a git repo of its own (is the submodule checked out?), so commit $c cannot be read" >&2
    missing=1
    continue
  fi
  if ! git -C "$sub" cat-file -e "$c^{commit}" 2>/dev/null; then
    echo "engine/$leaf: commit $c, which the umbrella records, is not in the local object store of $sub; this script never fetches: fetch it there yourself" >&2
    missing=1
    continue
  fi
  commits[$leaf]="$c"
done
[ "$missing" -eq 0 ] || die "a recorded commit cannot be read; nothing was run"

engine="${YGG_CONTAINER_ENGINE:-}"
if [ -z "$engine" ]; then
  if command -v podman >/dev/null; then engine=podman; else engine=docker; fi
fi
command -v "$engine" >/dev/null || die "the container engine $engine is not on PATH"
"$engine" info >/dev/null 2>&1 || die "the container engine $engine does not answer ($engine info failed)"

work="$(mktemp -d "${YGG_BASELINE_TMP:-${TMPDIR:-/tmp}}/nidavellir-baseline.XXXXXX")"
image="${YGG_BASELINE_IMAGE:-}"
cleanup() {
  # The module cache is read-only, and a rootful engine leaves its files to root: a container empties the folder.
  if [ -n "$image" ]; then
    "$engine" run --rm -v "$work:/w" --entrypoint /bin/sh "$image" -c 'chmod -R u+w /w; rm -rf /w/*' >/dev/null 2>&1 || true
  fi
  chmod -R u+w "$work" 2>/dev/null || true
  rm -rf -- "$work"
}
trap cleanup EXIT

if [ -z "$image" ]; then
  echo "building the image from $realm/devcontainer"
  "$engine" build -q -t localhost/ygg-stack-nidavellir-go:baseline -f "$realm/devcontainer/Containerfile" "$realm/devcontainer" >"$work/build.log" 2>&1 || {
    cat "$work/build.log" >&2
    image=""
    die "the image did not build"
  }
  image=localhost/ygg-stack-nidavellir-go:baseline
fi
echo "image: $image ($("$engine" image inspect --format '{{.Id}}' "$image" | cut -c 1-19))"

mkdir -p "$work/cache" "$work/leaves" "$work/logs"
# The engine must see the temp folder: a rung that cannot mount it would fail for a reason that is not the leaf's.
"$engine" run --rm -v "$work:/w" --entrypoint /bin/ls "$image" /w/cache >/dev/null 2>&1 ||
  die "the container engine cannot mount $work; set YGG_BASELINE_TMP to a folder it sees under the same path"
# The user the rungs run as: this script's own, by its ids (a rootful engine has no keep-id).
user=(--user "$(id -u):$(id -g)")
logs="${YGG_BASELINE_LOGS:-$work/logs}"
mkdir -p "$logs"

g() { git -c user.name=baseline -c user.email=baseline@example.invalid -c commit.gpgsign=false "$@"; }

pass=0 fail=0 nothing=0
for leaf in "${leaves[@]}"; do
  c="${commits[$leaf]}"
  sub="$umbrella/engine/$leaf"
  dir="$work/leaves/$leaf"
  mkdir -p "$dir"
  git -C "$sub" archive --format=tar "$c" | tar -x -C "$dir"
  # git archive leaves out what .gitattributes marks export-ignore: the export must be every file of the commit.
  want="$(git -C "$sub" ls-tree -r "$c" | awk '$2 == "blob"' | wc -l)"
  got="$(find "$dir" \( -type f -o -type l \) | wc -l)"
  [ "$want" -eq "$got" ] || die "engine/$leaf at $c: git archive gave $got files, the commit holds $want"
  g -C "$dir" init -q -b main
  g -C "$dir" add -A -f
  g -C "$dir" commit -q --no-verify -m "engine/$leaf at $c"
  g -C "$dir" switch -q -c work
  echo "== engine/$leaf at $c"
  for rung in "${rungs[@]}"; do
    log="$logs/$leaf-$rung.log"
    rc=0
    "$engine" run --rm "${user[@]}" -v "$dir:/leaf" -w /leaf -v "$work/cache:/cache" \
      --tmpfs /home/ygg:rw,mode=1777 -e HOME=/home/ygg -e GOMODCACHE=/cache/mod -e GOCACHE=/cache/build \
      "$image" "${scripts[$rung]}" >"$log" 2>&1 </dev/null || rc=$?
    if [ "$rc" -eq 0 ]; then
      pass_line "$leaf" "$rung" "$log"
      pass=$((pass + 1))
      if idle "$log"; then nothing=$((nothing + 1)); fi
    else
      echo "FAIL $leaf $rung (exit $rc)"
      grep -v '^go: downloading ' "$log" | tail -n 25 | sed 's/^/    /'
      fail=$((fail + 1))
    fi
  done
done
echo "baseline: $pass PASS ($nothing of them with nothing to check), $fail FAIL"
[ "$fail" -eq 0 ]
