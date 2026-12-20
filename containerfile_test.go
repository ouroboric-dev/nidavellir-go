// From helheim-go a964eba (containerfile_test.go), for an image without the API tools.
package nidavellir

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

var (
	fromLine   = regexp.MustCompile(`(?m)^FROM\s+(\S+)`)
	digestRef  = regexp.MustCompile(`^[a-z0-9][a-z0-9./_-]*(:[A-Za-z0-9._-]+)?@sha256:[0-9a-f]{64}$`)
	fetchCall  = regexp.MustCompile(`fetch (https://\S+) (\S+) ([0-9a-f]{64})`)
	goInstall  = regexp.MustCompile(`go install (\S+)`)
	pipedShell = regexp.MustCompile(`\|\s*(sudo\s+)?(ba|z)?sh\b`)
)

func TestTheStackImageIsMadeOfPinnedInputsOnly(t *testing.T) {
	text := mustRead(t, filepath.Join("devcontainer", "Containerfile"))
	froms := fromLine.FindAllStringSubmatch(text, -1)
	if len(froms) == 0 {
		t.Fatal("the Containerfile has no FROM line")
	}
	for _, f := range froms {
		if !digestRef.MatchString(f[1]) {
			t.Errorf("FROM %s is not pinned by digest", f[1])
		}
	}
	fetches := fetchCall.FindAllStringSubmatch(text, -1)
	if len(fetches) != 2 {
		t.Errorf("%d downloads are checked against a SHA-256; the ladder's two release binaries are", len(fetches))
	}
	if n := strings.Count(text, "curl "); n != 1 {
		t.Errorf("curl appears %d times; the one use is inside fetch, which checks the hash", n)
	}
	if !strings.Contains(text, `echo "$3  $2" | sha256sum -c -`) {
		t.Error("fetch does not check the download against its SHA-256 with sha256sum -c")
	}
	for _, f := range fetches {
		if !regexp.MustCompile(`/v?\d+\.\d+\.\d+/`).MatchString(f[1]) {
			t.Errorf("the download %s names no version", f[1])
		}
	}
	installs := goInstall.FindAllStringSubmatch(text, -1)
	if len(installs) == 0 {
		t.Error("govulncheck is installed with go install, at a version")
	}
	for _, i := range installs {
		if !regexp.MustCompile(`@v\d+\.\d+\.\d+$`).MatchString(i[1]) {
			t.Errorf("go install %s is not at a version", i[1])
		}
	}
	if pipedShell.MatchString(text) || strings.Contains(text, "@latest") || strings.Contains(strings.ToLower(text), ":latest") {
		t.Error("the Containerfile pipes a download into a shell or names a floating version")
	}
	// A root-owned /go/pkg would stop the agent's user from making a module cache (found on a real engine).
	if !strings.Contains(text, "rm -rf /go/pkg") {
		t.Error("the Containerfile leaves /go/pkg to root; the agent's user could not make its module cache")
	}
	// /go/bin is on PATH ahead of the tools and the golang image makes it world-writable: the agent could
	// shadow go or golangci-lint there (final review C-1).
	if !strings.Contains(text, "chown root:root /go/bin") || !strings.Contains(text, "chmod 0755 /go/bin") {
		t.Error("the Containerfile leaves /go/bin writable by the agent's user, and it is on PATH ahead of the tools")
	}
	for _, want := range []string{"golangci-lint", "osv-scanner", "govulncheck", "ygg-deps", "COPY checks/ /opt/ygg/checks/", "go-w"} {
		if !strings.Contains(text, want) {
			t.Errorf("the Containerfile lacks %q", want)
		}
	}
	// Every stage the build context can reach is a file of the realm: no link leads out of it, and it is
	// small enough to hash into a tag (gungnir's rule for a build context).
	if _, err := schema.HashContext("devcontainer"); err != nil {
		t.Errorf("devcontainer is not a build context: %v", err)
	}
}

func TestEveryCheckScriptIsExecutableAndShellcheckedByItsAuthor(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("devcontainer", "checks"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == "protected-common" { // the list of protected files is data, not a script
			continue
		}
		p := filepath.Join("devcontainer", "checks", e.Name())
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode()&0o111 == 0 {
			t.Errorf("%s is not executable", p)
		}
		b, _ := os.ReadFile(p)
		if !strings.HasPrefix(string(b), "#!/bin/bash\n") || !strings.Contains(string(b), "set -euo pipefail") {
			t.Errorf("%s does not start with #!/bin/bash and set -euo pipefail", p)
		}
	}
}

// The lint config is baked into /opt/ygg/checks/config with the scripts, where the agent cannot write: the
// COPY takes the whole folder, and the scripts read the config from beside themselves (B-049).
func TestTheLintConfigIsBakedWithTheScripts(t *testing.T) {
	b := mustRead(t, filepath.Join("devcontainer", "Containerfile"))
	if !strings.Contains(b, "COPY checks/ /opt/ygg/checks/") || !strings.Contains(b, "chmod -R a+rX,go-w /opt/ygg/checks") {
		t.Error("the Containerfile does not copy the whole checks folder as read-only")
	}
	if _, err := os.Stat(filepath.Join("devcontainer", "checks", "config", "golangci.yml")); err != nil {
		t.Error(err)
	}
	s := mustRead(t, filepath.Join("devcontainer", "checks", "go-static.sh"))
	if !strings.Contains(s, `$(dirname "$0")/config/golangci.yml`) {
		t.Error("go-static.sh does not read the config from beside itself")
	}
}

// goImage is helheim-go's Go image at a964eba: Go 1.26.12, which fixes GO-2026-7052 (net/http/httputil). One golang
// image, everywhere, in both Go realms.
const goImage = "docker.io/library/golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff"

// nodeImage is midgard-react's Node image, by digest (Node 22.23.3 and npm 10.9.9 on bookworm): the one image this
// realm adds to helheim-go's (the founder's rulings on the CG-T07 baseline), for the leaves whose tools are .mjs files
// run by node (gleipnir's converter and submit tool) and whose tests install a lock file with npm ci.
const nodeImage = "docker.io/library/node@sha256:efd0ab5780c2d9ab1f0f869571a00d5edb17793bff4cce4a2792e3eb0ffc7562"

// copyFrom finds a COPY --from, whatever it names: the stack build allows only a stage's name.
var copyFrom = regexp.MustCompile(`(?m)^COPY\s+--from=(\S+)\s`)

// The image is helheim-go's without the API tools and with node and npm: the same Go base by digest, the same pinned
// downloads of the tools it keeps, none of sqlc, oasdiff, vacuum or the authorisation harness, and node's binary and
// npm's tree copied from a stage that is midgard-react's Node image by digest, the one addition. When helheim-go or
// midgard-react is checked out beside this realm (the umbrella's realms/), its Containerfile is read and compared too.
func TestTheImagePinsWhatHelheimPins(t *testing.T) {
	cf := mustRead(t, filepath.Join("devcontainer", "Containerfile"))
	// The Containerfile builds from the image helheim-go pins. The CI job (OU-WI-05) runs the organisation's copy of
	// that image on ghcr.io: the same tag and digest, under the mirror's name.
	ref := regexp.MustCompile(`docker\.io/library/golang:[^\s",]+`)
	mirrorRef := regexp.MustCompile(`ghcr\.io/ouroboric-dev/mirror/golang:[^\s",]+`)
	mirrorGoImage := strings.Replace(goImage, "docker.io/library/golang:", "ghcr.io/ouroboric-dev/mirror/golang:", 1)
	for f, want := range map[string]struct {
		ref  *regexp.Regexp
		pins string
	}{
		filepath.Join("devcontainer", "Containerfile"):  {ref, goImage},
		filepath.Join(".github", "workflows", "ci.yml"): {mirrorRef, mirrorGoImage},
	} {
		found := want.ref.FindAllString(mustRead(t, f), -1)
		if len(found) == 0 {
			t.Errorf("%s names no golang image from %s", f, want.pins)
		}
		for _, got := range found {
			if got != want.pins {
				t.Errorf("%s pins %s; want %s", f, got, want.pins)
			}
		}
	}
	for _, tool := range []string{"sqlc", "oasdiff", "vacuum", "ygg-authz", "authz"} {
		if strings.Contains(cf, tool) {
			t.Errorf("the Containerfile names %s, a tool of an API leaf", tool)
		}
	}
	// The images the build reads are the FROM lines (the stack build pulls only those): the Go base and node's, each
	// pinned by digest, and node's is a stage named node. Every COPY --from names that stage.
	var images []string
	for _, m := range fromLine.FindAllStringSubmatch(cf, -1) {
		images = append(images, m[1])
	}
	if len(images) != 2 || !slices.Contains(images, goImage) || !slices.Contains(images, nodeImage) {
		t.Errorf("the Containerfile starts from %q; want exactly the Go base and node's image", images)
	}
	if !strings.Contains(cf, "FROM "+nodeImage+" AS node\n") {
		t.Errorf("node's image is not a stage named node: FROM %s AS node", nodeImage)
	}
	for _, m := range copyFrom.FindAllStringSubmatch(cf, -1) {
		if m[1] != "node" {
			t.Errorf("COPY --from=%s; the only one taken from is the node stage", m[1])
		}
	}
	for _, img := range images {
		if img != goImage && img != nodeImage {
			t.Errorf("the Containerfile reads the image %s; the one image it adds to helheim-go's is node's, %s", img, nodeImage)
		}
		if !digestRef.MatchString(img) {
			t.Errorf("the image %s is not pinned by digest", img)
		}
	}
	// From that stage, node's binary and npm's tree, and nothing else: not npx, corepack or yarn.
	copies := stageReads(cf)
	if !slices.Equal(copies, nodeReads) {
		t.Errorf("the Containerfile reads %q from other stages; want exactly node and npm from node:\n%q", copies, nodeReads)
	}
	if !strings.Contains(cf, "ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm") {
		t.Error("the Containerfile does not put npm on PATH as the Node image does")
	}
	for _, tool := range []string{"npx", "corepack", "yarn"} {
		if strings.Contains(cf, tool) {
			t.Errorf("the Containerfile names %s; from the Node image, only node and npm are taken", tool)
		}
	}
	if midgard, err := os.ReadFile(filepath.Join("..", "midgard-react", "devcontainer", "Containerfile")); err == nil {
		if !strings.Contains(string(midgard), "FROM "+nodeImage+" ") {
			t.Errorf("midgard-react's Containerfile no longer pins node as %s; pin the same one", nodeImage)
		}
	} else {
		t.Logf("midgard-react is not checked out beside this realm (%v); the node pin above is its pin", err)
	}
	helheim := filepath.Join("..", "helheim-go", "devcontainer", "Containerfile")
	theirs, err := os.ReadFile(helheim)
	if err != nil {
		t.Logf("helheim-go is not checked out beside this realm (%v); the pins above are its pins at a964eba", err)
		return
	}
	ours := fromLine.FindAllStringSubmatch(cf, -1)
	// The Go base is the stack stage's, the last FROM; node's stage comes first.
	if want := fromLine.FindAllStringSubmatch(string(theirs), -1); len(ours) == 0 || len(want) == 0 ||
		ours[len(ours)-1][1] != want[0][1] {
		t.Errorf("FROM %v; helheim-go's is %v", ours, want)
	}
	for _, m := range append(fetchCall.FindAllString(cf, -1), goInstall.FindAllString(cf, -1)...) {
		if !strings.Contains(string(theirs), m) {
			t.Errorf("the Containerfile has %q, which helheim-go's does not pin", m)
		}
	}
}

// joinContinuations joins lines that end with a backslash, as a Containerfile does.
func joinContinuations(text string) []string {
	var out []string
	var cur strings.Builder
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, " \t\r")
		if strings.HasPrefix(strings.TrimSpace(l), "#") && cur.Len() == 0 {
			out = append(out, l)
			continue
		}
		if body, ok := strings.CutSuffix(l, "\\"); ok {
			cur.WriteString(body + " ")
			continue
		}
		cur.WriteString(l)
		out = append(out, cur.String())
		cur.Reset()
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// Odin's stack build (gleipnir engine/gleipnir/sandbox/stackbuild.go, containerfileBases, at 8e95261) pulls only the
// images named in FROM lines and builds with --pull=never, so it refuses a Containerfile that reaches any other image.
// This test holds the realm's Containerfile to the same rule (the realm cannot import gleipnir): every FROM is scratch,
// an earlier stage or an image pinned by digest; every COPY --from= and RUN --mount=...from= names an earlier stage;
// there is no ADD. The stack build takes the last stage, since pack.yaml names no target, so that must be "stack".
func TestTheContainerfileObeysTheStackBuildersRule(t *testing.T) {
	var stages []string
	known := func(from string) bool {
		if n, err := strconv.Atoi(from); err == nil {
			return n >= 0 && n < len(stages)
		}
		return slices.Contains(stages, strings.ToLower(from))
	}
	for i, line := range joinContinuations(mustRead(t, filepath.Join("devcontainer", "Containerfile"))) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		switch strings.ToUpper(fields[0]) {
		case "FROM":
			var args []string
			for _, f := range fields[1:] {
				if !strings.HasPrefix(f, "--") {
					args = append(args, f)
				}
			}
			if len(args) == 0 {
				t.Fatalf("instruction %d: FROM names no image", i+1)
			}
			name := ""
			if len(args) >= 3 && strings.EqualFold(args[1], "AS") {
				name = strings.ToLower(args[2])
			}
			if img := args[0]; img != "scratch" && !known(img) && !digestRef.MatchString(img) {
				t.Errorf("instruction %d: FROM %s is not an image pinned by digest or an earlier stage", i+1, img)
			}
			stages = append(stages, name)
		case "COPY", "RUN":
			for _, f := range fields[1:] {
				for _, opt := range strings.Split(strings.TrimPrefix(f, "--mount="), ",") {
					from, ok := strings.CutPrefix(opt, "--from=")
					if !ok {
						from, ok = strings.CutPrefix(opt, "from=")
					}
					if ok && !known(from) {
						t.Errorf("instruction %d: %s from %q, which is not an earlier stage", i+1, strings.ToUpper(fields[0]), from)
					}
				}
			}
		case "ADD":
			t.Errorf("instruction %d: ADD may fetch a file nobody pinned; use COPY", i+1)
		}
	}
	if len(stages) == 0 || stages[len(stages)-1] != "stack" {
		t.Errorf("the stages are %q; the last, the one the stack build takes, must be stack", stages)
	}
}

// nodeReads are the only instructions that read from a stage or an image: node's binary and npm's tree.
var nodeReads = []string{
	"COPY --from=node /usr/local/bin/node /usr/local/bin/node",
	"COPY --from=node /usr/local/lib/node_modules/npm/ /usr/local/lib/node_modules/npm/",
}

// stageReads returns every instruction (continuation lines joined, spaces squeezed) that reads from a stage or an
// image: a COPY --from= or a RUN --mount=...from=, in either spelling of the option.
func stageReads(text string) []string {
	var reads []string
	for _, line := range joinContinuations(text) {
		fields := strings.Fields(line)
		if len(fields) == 0 || (!strings.EqualFold(fields[0], "COPY") && !strings.EqualFold(fields[0], "RUN")) {
			continue
		}
		for _, f := range fields[1:] {
			if strings.HasPrefix(f, "--from=") || (strings.HasPrefix(f, "--mount=") && strings.Contains(f, "from=")) {
				reads = append(reads, strings.Join(fields, " "))
				break
			}
		}
	}
	return reads
}

// The check that only node's binary and npm's tree are read from a stage must catch every way to read: a RUN mount, in
// either spelling, and a continued line, as well as a COPY.
func TestOnlyNodeAndNpmAreReadFromAStage(t *testing.T) {
	base := "FROM x@sha256:" + strings.Repeat("a", 64) + " AS node\nFROM y AS stack\n"
	base += strings.Join(nodeReads, "\n") + "\n"
	if got := stageReads(base); !slices.Equal(got, nodeReads) {
		t.Fatalf("the two COPY lines give %q", got)
	}
	for name, extra := range map[string]string{
		"mount with from=":      "RUN --mount=type=bind,from=node,target=/n cp -a /n/x /y\n",
		"mount with --from=":    "RUN --mount=type=bind,--from=node,target=/n cp -a /n/x /y\n",
		"mount after a comma":   "RUN --mount=target=/n,from=node cp -a /n/x /y\n",
		"continued mount":       "RUN --mount=type=bind,from=node,target=/n \\\n    cp -a /n/x /y\n",
		"another copy from":     "COPY --from=node /usr/local/bin/npx /usr/local/bin/npx\n",
		"copy from an image":    "COPY --from=docker.io/library/node:22 /usr/local/bin/node /n\n",
		"last line, no newline": "RUN --mount=from=node,target=/n \\",
	} {
		if got := stageReads(base + extra); slices.Equal(got, nodeReads) {
			t.Errorf("%s: the mutation is not seen; reads are %q", name, got)
		}
	}
}

// gleipnir's joinContinuations keeps a last instruction that ends with a backslash and no newline.
func TestJoinContinuationsKeepsAFinalContinuedLine(t *testing.T) {
	got := joinContinuations("RUN a \\\n    b \\")
	if len(got) != 1 || !strings.Contains(got[0], "RUN a") || !strings.Contains(got[0], "b") {
		t.Errorf("got %q", got)
	}
}
