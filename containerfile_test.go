// From helheim-go a964eba (containerfile_test.go), for an image without the API tools.
package nidavellir

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// copyFrom finds a COPY --from that names an image (a stage's name has no slash).
var copyFrom = regexp.MustCompile(`(?m)^COPY\s+--from=(\S+/\S+)\s`)

// The image is helheim-go's without the API tools and with node and npm: the same Go base by digest, the same pinned
// downloads of the tools it keeps, none of sqlc, oasdiff, vacuum or the authorisation harness, and node's binary and
// npm's tree copied from midgard-react's Node image by digest, the one addition. When helheim-go or midgard-react is checked out beside this
// realm (the umbrella's realms/), its Containerfile is read and compared too.
func TestTheImagePinsWhatHelheimPins(t *testing.T) {
	cf := mustRead(t, filepath.Join("devcontainer", "Containerfile"))
	ref := regexp.MustCompile(`docker\.io/library/golang:[^\s",]+`)
	for _, f := range []string{filepath.Join("devcontainer", "Containerfile"), filepath.Join(".github", "workflows", "ci.yml")} {
		found := ref.FindAllString(mustRead(t, f), -1)
		if len(found) == 0 {
			t.Errorf("%s names no golang image", f)
		}
		for _, got := range found {
			if got != goImage {
				t.Errorf("%s pins %s; want helheim-go's %s", f, got, goImage)
			}
		}
	}
	for _, tool := range []string{"sqlc", "oasdiff", "vacuum", "ygg-authz", "authz"} {
		if strings.Contains(cf, tool) {
			t.Errorf("the Containerfile names %s, a tool of an API leaf", tool)
		}
	}
	// The images the build reads: the FROM lines and the COPY --from of an image. Every one but the Go base is node's,
	// pinned by digest, and only node's binary is taken from it.
	var images []string
	for _, m := range fromLine.FindAllStringSubmatch(cf, -1) {
		images = append(images, m[1])
	}
	for _, m := range copyFrom.FindAllStringSubmatch(cf, -1) {
		images = append(images, m[1])
	}
	for _, img := range images {
		if img != goImage && img != nodeImage {
			t.Errorf("the Containerfile reads the image %s; the one image it adds to helheim-go's is node's, %s", img, nodeImage)
		}
		if !digestRef.MatchString(img) {
			t.Errorf("the image %s is not pinned by digest", img)
		}
	}
	// From that image, node's binary and npm's tree, and nothing else: not npx, corepack or yarn.
	var copies []string
	for _, line := range strings.Split(cf, "\n") {
		if strings.Contains(line, "--from=") {
			copies = append(copies, line)
		}
	}
	want := []string{
		"COPY --from=" + nodeImage + " /usr/local/bin/node /usr/local/bin/node",
		"COPY --from=" + nodeImage + " /usr/local/lib/node_modules/npm/ /usr/local/lib/node_modules/npm/",
	}
	if !slices.Equal(copies, want) {
		t.Errorf("the Containerfile takes %q from other images; want exactly node and npm from the pinned Node image:\n%q", copies, want)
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
	if want := fromLine.FindAllStringSubmatch(string(theirs), -1); len(ours) == 0 || len(want) == 0 || ours[0][1] != want[0][1] {
		t.Errorf("FROM %v; helheim-go's is %v", ours, want)
	}
	for _, m := range append(fetchCall.FindAllString(cf, -1), goInstall.FindAllString(cf, -1)...) {
		if !strings.Contains(string(theirs), m) {
			t.Errorf("the Containerfile has %q, which helheim-go's does not pin", m)
		}
	}
}
