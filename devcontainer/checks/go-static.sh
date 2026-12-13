#!/bin/bash
# From helheim-go a964eba (devcontainer/checks/go-static.sh), without the API parts and the docs (a rung of its own
# here), in module mode, and with the leaf's own lint config when it has one.
# Rung 1 of the ladder for a Go tool leaf (spec §9.5): the protected files, no forged generated-code header,
# formatting, vet and lint. Run in the leaf's top folder. The first problem ends it, with what to fix in the output.
set -euo pipefail
# The tools are found in the image's root-owned folders only, never in one the agent can write (/go/bin).
export PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"
# The leaf is a Go module of its own, pinned by version by its siblings: a go.work above it changes nothing.
export GOWORK=off
# shellcheck source-path=SCRIPTDIR source=lib/result.sh
. "$(dirname "$0")/lib/result.sh"
ygg_start static
# The module cache is kept between runs and the agent can write it. A dependency edited there (an init that
# exits 0 makes a failing test report ok) is caught: the cache must match go.sum, which the diff shows.
{ go mod download && go mod verify; } >/dev/null 2>&1 || {
  ygg_stage none policy "the module cache does not match go.sum, a dependency in it was changed"
  echo "the module cache does not match go.sum, a dependency in it was changed:"
  go mod verify 2>&1 || go mod download 2>&1 || true
  exit 1
}
echo "== protected paths"
# The files that configure the checks of a product are protected: the dev container, the CI, the lint, licence
# and base-CI configuration, and the Go lint configuration. The list is protected-common beside this script
# (the same file in every build realm) plus the Go names below. A task's change to one is refused, against the
# commit the task started from (main): added, changed, deleted, moved, swapped for a symlink (a type change),
# not added to git yet, or hidden by .gitignore. So the leaf's own lint config, which golangci-lint reads below
# when the leaf has one, is the one on main: a task cannot swap, hide or edit it. With no main to compare
# to (a branch called main: a tag or any other ref of that name does not count), or no list, the rung fails: it
# never passes unchecked.
# git reads the variables below from the environment and they change what a pathspec means (a literal one
# turns :(glob)**/.yamllint into a name no file has), so the protected step does not trust them.
unset GIT_LITERAL_PATHSPECS GIT_GLOB_PATHSPECS GIT_NOGLOB_PATHSPECS GIT_ICASE_PATHSPECS
if ! git rev-parse -q --verify refs/heads/main >/dev/null; then
  ygg_stage none policy "static: there is no main branch to compare this task with, so the protected files cannot be checked"
  echo "static: there is no main branch to compare this task with, so the protected files cannot be checked."
  echo "Make the commit the task started from a branch called main."
  exit 1
fi
# A main that does not connect to HEAD (a shallow clone, or unrelated histories) has no merge base.
if ! base="$(git merge-base HEAD refs/heads/main 2>/dev/null)"; then
  ygg_stage none policy "static: the merge base of this task and main could not be found (a shallow clone, or histories that do not connect), so the protected files cannot be checked"
  echo "static: the merge base of this task and main could not be found (a shallow clone, or histories that do not"
  echo "connect), so the protected files cannot be checked. Fetch main's history to the commit the task started from."
  exit 1
fi
list="$(dirname "${BASH_SOURCE[0]}")/protected-common"
roots=()
globs=()
if [ -r "$list" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line#"${line%%[![:space:]]*}"}"
    line="${line%"${line##*[![:space:]]}"}"
    case "$line" in
      '' | '#'*) ;;
      ':(glob)'*) globs+=("$line") ;;
      *) roots+=("$line") ;;
    esac
  done <"$list"
fi
if [ "$((${#roots[@]} + ${#globs[@]}))" -eq 0 ]; then
  ygg_stage none policy "static: the list of protected files, protected-common, is missing or empty (looked for $list), so they cannot be checked"
  echo "static: the list of protected files, protected-common, is missing or empty (looked for $list), so they cannot be checked."
  exit 1
fi
globs+=(':(glob)**/.golangci.yml' ':(glob)**/.golangci.yaml' ':(glob)**/.golangci.toml' ':(glob)**/.golangci.json')
# Installed packages carry their own config files and no tool reads one from there for the leaf, so the glob
# entries skip node_modules, in the listing of the files git does not track only: a tracked file is a change
# wherever it is. The root-anchored entries (.github/, .devcontainer/, ...) skip nothing: whatever is in them is
# protected.
# No --diff-filter (a type change is a change), and no --exclude-standard (an ignored file is listed too).
# Each git command is checked: a failing one fails the rung, and the message names the step it failed in.
step="the protected files"
gitfail() {
  ygg_stage none policy "static: git failed while $step were checked ($*), so they cannot be checked"
  echo "static: git failed while $step were checked ($*), so they cannot be checked."
  exit 1
}
changed=""
# The root folders go to git without their trailing slash: a pathspec with one matches a folder only, so a
# folder added as a symlink would pass. A plain folder name matches the folder and all that is in it.
if [ "${#roots[@]}" -gt 0 ]; then
  changed+="$(git diff --no-renames --name-only "$base" -- "${roots[@]%/}")" || gitfail diff
  changed+=$'\n'"$(git ls-files --others -- "${roots[@]%/}")" || gitfail ls-files
fi
# globs always has the Go names, so it is never empty.
changed+=$'\n'"$(git diff --no-renames --name-only "$base" -- "${globs[@]}")" || gitfail diff
changed+=$'\n'"$(git ls-files --others -- "${globs[@]}" ':(exclude,glob)**/node_modules/**')" || gitfail ls-files
changed="$(printf '%s\n' "$changed" | sed '/^$/d' | sort -u)"
if [ -n "$changed" ]; then
  pairs=()
  while IFS= read -r f; do pairs+=(policy "$f configures the checks, it is protected, and this task changed it: put it back as it was; if the check is wrong, say so in your report"); done <<<"$changed"
  ygg_stage none "${pairs[@]}"
  echo "static: these files configure the checks, they are protected, and this task changed them:"
  printf '%s\n' "$changed" | sed 's/^/  /'
  echo "Put them back as they were; if the check is wrong, say so in your report."
  exit 1
fi
echo "== generated headers"
# golangci-lint skips a file whose header says it is generated (Go's marker, "// Code generated ... DO NOT EDIT.")
# unless the config says `generated: disable`, and a leaf's own config need not say so: a header the agent writes
# would turn the linter off for that file. This realm has no generator, so no file of a task may claim to be
# generated: every Go file the task added or changed (committed or not, tracked or not) that carries the marker is
# refused. A file that was generated on main and is left as it was is not the task's. Nothing is skipped, not even
# node_modules/ (golangci-lint lints Go files there too). The listings are NUL-separated: git quotes a name that is
# not ASCII ("g\303\251n.go") in its plain listing, and a name may hold a newline.
step="the generated headers"
gofiles="$YGG_TMP/gofiles"
git diff -z --no-renames --name-only --diff-filter=d "$base" -- '*.go' >"$gofiles" || gitfail diff
git ls-files -z --others -- '*.go' >>"$gofiles" || gitfail ls-files
forged=()
while IFS= read -r -d '' f; do
  [ -f "$f" ] || continue
  if grep -qE '^// Code generated .* DO NOT EDIT\.$' -- "$f"; then forged+=("$f"); fi
done < <(sort -zu "$gofiles")
if [ "${#forged[@]}" -gt 0 ]; then
  pairs=()
  for f in "${forged[@]}"; do pairs+=(policy "$f says it is generated code (\"// Code generated ... DO NOT EDIT.\"); no generator writes this leaf, so a task writes no such header: take it out"); done
  ygg_stage none "${pairs[@]}"
  echo "static: these files say they are generated code, and no generator writes this leaf; take the header out:"
  printf '  %s\n' "${forged[@]}"
  exit 1
fi
echo "== gofmt"
unformatted="$(gofmt -l . || true)"
if [ -n "$unformatted" ]; then
  pairs=()
  while IFS= read -r f; do pairs+=(lint "$f is not gofmt-clean: run gofmt -w on it"); done <<<"$unformatted"
  ygg_stage none "${pairs[@]}"
  echo "These files are not gofmt-clean; run gofmt -w on them:"
  echo "$unformatted"
  exit 1
fi
echo "== go vet"
# The machine mode of go vet exits 0 with findings and writes them to stdout; the text mode keeps the exit code and the
# log. A package that does not type-check has no finding in the JSON, only the message on stderr: then the message is
# the finding.
# The fallback for a type error read from stderr can go when the pin moves to a gleipnir whose go-vet-json reads it (4d4fdb8).
vet_stage() {
  if [ -s "$2" ] && ! grep -q '"message"' "$1"; then
    ygg_stage none build "$(head -c 3500 "$2")"
  else
    ygg_tool_stage go-vet-json build "go vet wrote no report; see the log" "$1"
  fi
}
if ygg_typed; then
  go vet -json ./... >"$YGG_TMP/vet.json" 2>"$YGG_TMP/vet.err" || true
  vet_stage "$YGG_TMP/vet.json" "$YGG_TMP/vet.err"
fi
go vet ./...
echo "== golangci-lint"
# The leaf's own lint config when it has one, at its top folder, by the names golangci-lint looks for in that order:
# the protected step above made sure it is the one on main. It is read in place, so the paths it names are the
# leaf's. It must be a regular file: a link could lead out of the leaf. With none, the realm's config, baked beside
# this script. A leaf's config may let golangci-lint skip a file with a "Code generated" header (its default); the
# step "generated headers" above refuses such a header in any file the task touched, so a task cannot use it.
conf="$(dirname "$0")/config/golangci.yml"
for f in .golangci.yml .golangci.yaml .golangci.toml .golangci.json; do
  if [ -e "$f" ] || [ -L "$f" ]; then
    if [ ! -f "$f" ] || [ -L "$f" ]; then
      ygg_stage none policy "static: $f is not a regular file; the leaf's lint config must be one, in the leaf's top folder"
      echo "static: $f is not a regular file; the leaf's lint config must be one, in the leaf's top folder."
      exit 1
    fi
    conf="$f"
    break
  fi
done
echo "config: $conf"
lint=(golangci-lint run --config "$conf")
if ygg_typed; then
  lint+=(--output.json.path "$YGG_TMP/golangci.json")
fi
# The report is written when the run ends; a run that failed before it (a config it cannot read) has none, and the
# stage then falls back to the one message.
"${lint[@]}" ./... || {
  rc=$?
  ygg_tool_stage golangci-json build "golangci-lint failed (exit $rc) and wrote no report; see the log" "$YGG_TMP/golangci.json"
  exit "$rc"
}
