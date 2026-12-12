#!/bin/bash
# From helheim-go a964eba (devcontainer/checks/go-static.sh, its docs step): the docs rung, with a typed result,
# around docs.sh, which stays byte for byte the file every build realm shares (check-repos.sh --check shared).
# Every markdown file under docs/ has the front matter the docs standard asks for, a plain file name, and links that
# point at files that exist. Run in the leaf's top folder; it reads and changes nothing.
set -euo pipefail
# The tools are found in the image's root-owned folders only, never in one the agent can write (/go/bin).
export PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"
# shellcheck source-path=SCRIPTDIR source=lib/result.sh
. "$(dirname "$0")/lib/result.sh"
ygg_start docs
rc=0
"$(dirname "$0")/docs.sh" >"$YGG_TMP/docs.txt" 2>&1 || rc=$?
cat "$YGG_TMP/docs.txt"
if [ "$rc" -ne 0 ]; then
  # One finding for each problem docs.sh names: its lines but for the count it ends with.
  pairs=()
  while IFS= read -r line; do
    [[ -z "$line" || "$line" =~ ^docs:\ [0-9]+\ problem ]] || pairs+=(policy "$line")
  done <"$YGG_TMP/docs.txt"
  [ "${#pairs[@]}" -gt 0 ] || pairs=(policy "the docs check failed with exit $rc")
  ygg_stage none "${pairs[@]}"
  exit "$rc"
fi
