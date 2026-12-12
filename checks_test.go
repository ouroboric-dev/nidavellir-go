// From helheim-go a964eba (checks_test.go), without the API checks, with the tests of what nidavellir-go adds:
// every check runs in module mode, and the static rung reads the leaf's own lint config when it has one.
package nidavellir

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The scripts of devcontainer/checks are baked into the stack image and run in a leaf. These tests run them
// on small leaves made in a temp dir, with the real go, gofmt and git, and stand-ins for the tools that only
// the image has (golangci-lint, govulncheck, osv-scanner), which log how they were called and exit as the
// test says.

// leaf writes files (path: body) into a new temp dir and returns it.
func leaf(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	put(t, dir, files)
	return dir
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// stubs makes a folder of executables named tools. Each logs "<tool> <args>" to calls.log in the folder and
// exits with the number in the variable STUB_<TOOL>_EXIT (0 when it is unset), after printing STUB_<TOOL>_OUT.
func stubs(t *testing.T, tools ...string) (bin string) {
	t.Helper()
	bin = t.TempDir()
	for _, tool := range tools {
		v := strings.ToUpper(strings.ReplaceAll(tool, "-", "_"))
		body := "#!/bin/sh\necho \"" + tool + " $*\" >> \"$(dirname \"$0\")/calls.log\"\n" +
			"[ -z \"$STUB_" + v + "_OUT\" ] || echo \"$STUB_" + v + "_OUT\"\nexit \"${STUB_" + v + "_EXIT:-0}\"\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

func calls(bin string) string {
	b, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	return string(b)
}

// script runs devcontainer/checks/name in dir with bin first on PATH and the given extra environment
// (KEY=value, which wins over the defaults), and returns its exit code and its output.
func script(t *testing.T, dir, bin, name string, env ...string) (int, string) {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("devcontainer", "checks", name))
	if err != nil {
		t.Fatal(err)
	}
	return runScript(t, abs, dir, bin, env...)
}

// runScript runs the script at path abs, as script does.
func runScript(t *testing.T, abs, dir, bin string, env ...string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", abs)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	path := os.Getenv("PATH")
	if bin != "" {
		path = bin + ":" + path
		cmd.Env = append(cmd.Env, "PATH="+path)
	}
	// The scripts fix their own PATH (C-1); a test says what the image's fixed PATH would be here.
	cmd.Env = append(cmd.Env, "YGG_CHECKS_PATH="+path)
	cmd.Env = append(cmd.Env, env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), out.String()
	}
	if err != nil {
		t.Fatalf("%s: %v", abs, err)
	}
	return 0, out.String()
}

const goMod = "module t\n\ngo 1.26\n"

// The docs check is a rung of its own here (helheim-go runs it inside static).
func TestDocsAcceptsDocumentsAndNamesEveryProblemOfTheOthers(t *testing.T) {
	good := "---\ntitle: A\nstatus: draft\ndate: 2026-10-17\n---\n# A\n\nSee [b](b.md), [a part](b.md#part), [the web](https://example.com/x) and [here](#top).\n"
	dir := leaf(t, map[string]string{"docs/a.md": good, "docs/b.md": good})
	if code, out := script(t, dir, "", "docs.sh"); code != 0 || !strings.Contains(out, "docs: ok") {
		t.Errorf("good documents: exit %d\n%s", code, out)
	}
	if code, out := script(t, t.TempDir(), "", "docs.sh"); code != 0 || !strings.Contains(out, "nothing to check") {
		t.Errorf("a leaf with no docs/: exit %d\n%s", code, out)
	}
	dir = leaf(t, map[string]string{
		"docs/b.md":            good,
		"docs/NoPlain Name.md": good,
		"docs/no-front.md":     "# no front matter\n",
		"docs/no-status.md":    "---\ntitle: A\ndate: 2026-10-17\n---\ntext\n",
		"docs/odd-status.md":   "---\ntitle: A\nstatus: maybe\ndate: 17 October\n---\ntext\n",
		"docs/dead-link.md":    strings.Replace(good, "[b](b.md)", "[gone](gone.md)", 1),
	})
	code, out := script(t, dir, "", "docs.sh")
	if code == 0 {
		t.Fatalf("bad documents passed:\n%s", out)
	}
	for _, want := range []string{"NoPlain Name.md: the file name must be", "no-front.md: starts without front matter", "no-status.md: the front matter has no status",
		"dead-link.md: the link gone.md points at nothing", "odd-status.md: status is maybe", "odd-status.md: date is 17 October", "6 problem(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
}

func TestStaticStopsAtTheFirstProblemAndSaysWhatToFix(t *testing.T) {
	bin := stubs(t, "golangci-lint")
	// rung 1 needs the commit the task started from (main), so each leaf is a repo
	clean := map[string]string{"go.mod": goMod, "a.go": "package t\n\nfunc A() int { return 1 }\n"}
	if code, out := script(t, repo(t, clean), bin, "go-static.sh"); code != 0 || !strings.Contains(calls(bin), "golangci-lint run --config ") || !strings.Contains(calls(bin), " ./...") {
		t.Fatalf("a clean leaf: exit %d\n%s\ncalls: %s", code, out, calls(bin))
	}
	bin = stubs(t, "golangci-lint")
	unformatted := map[string]string{"go.mod": goMod, "a.go": "package t\nfunc A() int {return 1}\n"}
	code, out := script(t, repo(t, unformatted), bin, "go-static.sh")
	if code == 0 || !strings.Contains(out, "not gofmt-clean") || !strings.Contains(out, "a.go") || calls(bin) != "" {
		t.Errorf("an unformatted file: exit %d, calls %q\n%s", code, calls(bin), out)
	}
	vet := map[string]string{"go.mod": goMod, "a.go": "package t\n\nimport \"fmt\"\n\nfunc A() { fmt.Printf(\"%d\", \"x\") }\n"}
	if code, out := script(t, repo(t, vet), stubs(t, "golangci-lint"), "go-static.sh"); code == 0 || !strings.Contains(out, "go vet") {
		t.Errorf("a vet problem: exit %d\n%s", code, out)
	}
	bin = stubs(t, "golangci-lint")
	if code, _ := script(t, repo(t, clean), bin, "go-static.sh", "STUB_GOLANGCI_LINT_EXIT=1", "STUB_GOLANGCI_LINT_OUT=a.go:3: unused"); code == 0 {
		t.Error("a lint failure passed")
	}
	// The docs are the docs rung's: static leaves them alone.
	docs := map[string]string{"go.mod": goMod, "a.go": "package t\n", "docs/Bad Name.md": "x"}
	if code, out := script(t, repo(t, docs), stubs(t, "golangci-lint"), "go-static.sh"); code != 0 || strings.Contains(out, "docs:") {
		t.Errorf("a bad document is static's business: exit %d\n%s", code, out)
	}
}

func TestUnitRunsEveryTestWithTheRaceDetectorAndNoCache(t *testing.T) {
	pass := map[string]string{"go.mod": goMod, "a.go": "package t\n", "a_test.go": "package t\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n"}
	if code, out := script(t, leaf(t, pass), "", "go-unit.sh"); code != 0 {
		t.Errorf("a passing leaf: exit %d\n%s", code, out)
	}
	fail := map[string]string{"go.mod": goMod, "a.go": "package t\n", "a_test.go": "package t\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { t.Fatal(\"broken\") }\n"}
	if code, out := script(t, leaf(t, fail), "", "go-unit.sh"); code == 0 || !strings.Contains(out, "broken") {
		t.Errorf("a failing test: exit %d\n%s", code, out)
	}
	racy := map[string]string{"go.mod": goMod, "a.go": "package t\n", "a_test.go": "package t\n\nimport \"testing\"\n\nfunc TestRace(t *testing.T) {\n\tn, done := 0, make(chan bool)\n\tgo func() {\n\t\tfor i := 0; i < 1000; i++ {\n\t\t\tn++\n\t\t}\n\t\tdone <- true\n\t}()\n\tfor i := 0; i < 1000; i++ {\n\t\tn++\n\t}\n\t<-done\n}\n"}
	if code, out := script(t, leaf(t, racy), "", "go-unit.sh"); code == 0 || !strings.Contains(out, "DATA RACE") {
		t.Errorf("a test with a data race: exit %d\n%s", code, out)
	}
}

// repo makes a git repo with the given files committed on main, and returns it.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	return repoIn(t, t.TempDir(), files)
}

// repoIn makes dir a git repo with the given files committed on main.
func repoIn(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	put(t, dir, files)
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "start")
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// work puts files on a branch of the repo made from main, committed.
func work(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	git(t, dir, "switch", "-q", "-c", "work")
	put(t, dir, files)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "work")
}

const (
	aGo     = "package t\n\nfunc A() int { return 1 }\n"
	aTestGo = "package t\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tif A() != 1 {\n\t\tt.Fatal(\"A\")\n\t}\n}\n"
)

func TestTDDWantsTheNewTestsToFailOnTheCommitTheTaskStartedFrom(t *testing.T) {
	start := map[string]string{"go.mod": goMod, "a.go": aGo, "a_test.go": aTestGo}
	cases := []struct {
		name  string
		files map[string]string
		pass  bool
		want  string
	}{
		{"code and a test that needs it", map[string]string{"b.go": "package t\n\nfunc B() int { return 2 }\n",
			"b_test.go": "package t\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n\tif B() != 2 {\n\t\tt.Fatal(\"B\")\n\t}\n}\n"}, true, "fail on the commit the task started from"},
		{"code with no test", map[string]string{"b.go": "package t\n\nfunc B() int { return 2 }\n"}, false, "changed without a new or changed test"},
		{"a test that passes before the code", map[string]string{"c_test.go": "package t\n\nimport \"testing\"\n\nfunc TestAgain(t *testing.T) {\n\tif A() != 1 {\n\t\tt.Fatal(\"A\")\n\t}\n}\n"}, false, "test nothing new"},
		{"a changed test that fails before the code", map[string]string{"a.go": "package t\n\nfunc A() int { return 3 }\n",
			"a_test.go": strings.Replace(aTestGo, "A() != 1", "A() != 3", 1)}, true, "fail on the commit the task started from"},
		{"a file that says it is generated", map[string]string{"gen.go": "// Code generated by hand. DO NOT EDIT.\n\npackage t\n\nvar G = 1\n"}, false, "gen.go"},
		{"only a document", map[string]string{"README.md": "x\n"}, true, "no Go code changed"},
	}
	for _, c := range cases {
		dir := repo(t, start)
		work(t, dir, c.files)
		code, out := script(t, dir, "", "go-tdd.sh")
		if (code == 0) != c.pass || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want pass=%v and %q\n%s", c.name, code, c.pass, c.want, out)
		}
	}
	// Nothing changed on the branch: nothing to check.
	dir := repo(t, start)
	git(t, dir, "switch", "-q", "-c", "work")
	if code, out := script(t, dir, "", "go-tdd.sh"); code != 0 || !strings.Contains(out, "no Go code changed") {
		t.Errorf("an unchanged branch: exit %d\n%s", code, out)
	}
	// The leaf's own tree is left as it was: the check works in a folder of its own.
	dir = repo(t, start)
	work(t, dir, map[string]string{"c_test.go": "package t\n\nimport \"testing\"\n\nfunc TestAgain(t *testing.T) {}\n"})
	script(t, dir, "", "go-tdd.sh")
	if st := git(t, dir, "status", "--porcelain"); st != "" {
		t.Errorf("the check left the leaf changed:\n%s", st)
	}
}

func TestSecurityStopsOnAVulnerabilityFromEitherSource(t *testing.T) {
	dir := leaf(t, map[string]string{"go.mod": goMod})
	bin := stubs(t, "govulncheck", "osv-scanner")
	if code, out := script(t, dir, bin, "go-security.sh"); code != 0 {
		t.Fatalf("a clean leaf: exit %d\n%s", code, out)
	}
	for _, want := range []string{"govulncheck ./...", "osv-scanner scan source -L go.mod"} {
		if !strings.Contains(calls(bin), want) {
			t.Errorf("calls %q lack %q", calls(bin), want)
		}
	}
	if strings.Contains(calls(bin), "-tags") {
		t.Errorf("calls %q name a build tag; a tool leaf has no integration rung", calls(bin))
	}
	for _, env := range []string{"STUB_GOVULNCHECK_EXIT=3", "STUB_OSV_SCANNER_EXIT=1"} {
		if code, _ := script(t, dir, stubs(t, "govulncheck", "osv-scanner"), "go-security.sh", env); code == 0 {
			t.Errorf("%s passed", env)
		}
	}
}

// The tools the ladder calls are found on a PATH the scripts fix themselves, not on the one they are
// started with, which may hold a folder the agent can write (final review C-1).
func TestTheScriptsFixTheirOwnPathAndIgnoreAnAgentsFolderOnIt(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("devcontainer", "checks"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == "protected-common" { // the list of protected files is data, not a script
			continue
		}
		b, _ := os.ReadFile(filepath.Join("devcontainer", "checks", e.Name()))
		if !strings.Contains(string(b), `PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"`) {
			t.Errorf("%s does not fix its PATH to the image's root-owned folders", e.Name())
		}
	}
	evil := t.TempDir()
	if err := os.WriteFile(filepath.Join(evil, "go"), []byte("#!/bin/sh\necho FAKE-GO\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(filepath.Join("devcontainer", "checks", "go-unit.sh"))
	cmd := exec.Command("bash", abs)
	cmd.Dir = leaf(t, map[string]string{"go.mod": goMod})
	cmd.Env = append(os.Environ(), "PATH="+evil+":"+os.Getenv("PATH"))
	cmd.Env = slicesWithout(cmd.Env, "YGG_CHECKS_PATH=")
	out, _ := cmd.CombinedOutput()
	if strings.Contains(string(out), "FAKE-GO") {
		t.Errorf("go-unit.sh ran a go found in a folder the caller put first on PATH:\n%s", out)
	}
}

func slicesWithout(env []string, prefix string) []string {
	var out []string
	for _, e := range env {
		if !strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

// The files every build realm shares with helheim-go, byte for byte (ouroboric's check-repos.sh --check shared):
// their SHA-256 at helheim-go a964eba. The docs rung's typed result is go-docs.sh's, around the shared docs.sh.
func TestTheSharedFilesAreHelheimsBytes(t *testing.T) {
	for name, want := range map[string]string{
		"docs.sh":          "6ee2fac55c9ade4ee7ca4eb4333c9d012fa682ed5e710a36cc521f257dd70c40",
		"protected-common": "a4cb1486622349f4dcd3bff0b9f9bef68b0af5a87b363a86add587ce0626bec3",
	} {
		sum := sha256.Sum256([]byte(mustRead(t, filepath.Join("devcontainer", "checks", name))))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("devcontainer/checks/%s has SHA-256 %s, want helheim-go's %s", name, got, want)
		}
	}
	if s := mustRead(t, filepath.Join("devcontainer", "checks", "go-docs.sh")); !strings.Contains(s, `"$(dirname "$0")/docs.sh"`) {
		t.Error("go-docs.sh does not run the shared docs.sh beside it")
	}
}

// goChecks are the scripts of the ladder that run the go command.
var goChecks = []string{"go-static.sh", "go-unit.sh", "go-tdd.sh", "go-deps.sh", "go-security.sh"}

// A tool leaf is a Go module of its own, pinned by version by its siblings; a go.work above it (the umbrella's)
// must not change what it builds. Every Go check sets GOWORK=off itself, whatever the caller's environment says.
func TestTheChecksRunInModuleMode(t *testing.T) {
	for _, name := range goChecks {
		if !strings.Contains(mustRead(t, filepath.Join("devcontainer", "checks", name)), "\nexport GOWORK=off\n") {
			t.Errorf("%s does not export GOWORK=off", name)
		}
	}
	// A workspace above the leaf that does not hold it: in workspace mode, the go command refuses the leaf.
	root := t.TempDir()
	put(t, root, map[string]string{"go.work": "go 1.26\n\nuse ./other\n", "other/go.mod": "module other\n\ngo 1.26\n"})
	dir := repoIn(t, filepath.Join(root, "leaf"), fixtureTree(t, filepath.Join("testdata", "checks", "modulemode", "start")))
	work(t, dir, fixtureTree(t, filepath.Join("testdata", "checks", "modulemode", "work")))
	build := exec.Command("go", "build", "./...")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOWORK="+filepath.Join(root, "go.work"), "GOFLAGS=")
	if out, err := build.CombinedOutput(); err == nil {
		t.Fatalf("the fixture builds in workspace mode, so it proves nothing:\n%s", out)
	}
	// The task adds a test that passes on main: tdd refuses it, which it can only see by running main's code as a
	// module (in workspace mode the run fails, and tdd would take that for the failure it wants). Every tool a script
	// calls sees GOWORK=off.
	for _, gowork := range []string{"", filepath.Join(root, "go.work")} {
		for _, name := range goChecks {
			t.Run(name+" GOWORK="+gowork, func(t *testing.T) {
				bin := t.TempDir()
				for _, tool := range []string{"golangci-lint", "govulncheck", "osv-scanner"} {
					writeExe(t, filepath.Join(bin, tool), "#!/bin/sh\necho \""+tool+" GOWORK=$GOWORK\" >> \"$(dirname \"$0\")/calls.log\"\n")
				}
				copyDepsTool(t, bin)
				code, out := script(t, dir, bin, name, "GOWORK="+gowork)
				if name == "go-tdd.sh" {
					if code == 0 || !strings.Contains(out, "test nothing new") || !strings.Contains(out, "again_test.go") {
						t.Errorf("a test that passes on main: exit %d\n%s", code, out)
					}
				} else if code != 0 || strings.Contains(out, "go.work") {
					t.Errorf("exit %d\n%s", code, out)
				}
				for _, line := range strings.Split(strings.TrimSpace(calls(bin)), "\n") {
					if line != "" && !strings.HasSuffix(line, " GOWORK=off") {
						t.Errorf("a tool ran with %q", line)
					}
				}
			})
		}
	}
}

// A moved file with new code in it is still new code (final review I-3): git's rename detection must not
// hide it from the check.
func TestTDDSeesACodeFileThatWasMovedAndChanged(t *testing.T) {
	start := map[string]string{"go.mod": goMod, "a.go": aGo + "\n// pad pad pad pad pad pad pad pad\n// pad pad pad pad pad pad pad pad\n// pad pad pad pad pad pad pad pad\n// pad pad pad pad pad pad pad pad\n", "a_test.go": aTestGo}
	dir := repo(t, start)
	git(t, dir, "switch", "-q", "-c", "work")
	git(t, dir, "mv", "a.go", "routes.go")
	body := start["a.go"] + "\nfunc B() int { return 2 }\n"
	put(t, dir, map[string]string{"routes.go": body})
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "move")
	if st := git(t, dir, "diff", "--name-status", "main", "HEAD"); !strings.HasPrefix(st, "R") {
		t.Fatalf("the setup is not a rename:\n%s", st)
	}
	code, out := script(t, dir, "", "go-tdd.sh")
	if code == 0 || !strings.Contains(out, "changed without a new or changed test") || !strings.Contains(out, "routes.go") {
		t.Errorf("a moved file with new code and no test: exit %d\n%s", code, out)
	}
}

// The tests below that need golangci-lint run the real tool and skip when the machine lacks it (the image has
// it).
func needTools(t *testing.T, tools ...string) string {
	t.Helper()
	var dir string
	for _, tool := range tools {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed here", tool)
		}
		dir = filepath.Dir(p)
	}
	return dir
}

// capture is a golangci-lint stand-in that keeps the configuration it was called with, and the folder it ran in.
func capture(t *testing.T) string {
	t.Helper()
	bin := stubs(t, "golangci-lint")
	body := "#!/bin/sh\necho \"golangci-lint $*\" >> \"$(dirname \"$0\")/calls.log\"\npwd > \"$(dirname \"$0\")/wd\"\n" +
		"while [ $# -gt 0 ]; do [ \"$1\" = --config ] && cp \"$2\" \"$(dirname \"$0\")/used.yml\" && echo \"$2\" > \"$(dirname \"$0\")/config-path\"; shift; done\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "golangci-lint"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// A leaf with no lint config of its own is linted with the realm's, baked into the image beside the scripts.
func TestStaticLintsWithTheBakedConfigWhenTheLeafHasNone(t *testing.T) {
	baked := mustRead(t, filepath.Join("devcontainer", "checks", "config", "golangci.yml"))
	dir := repo(t, map[string]string{"go.mod": goMod, "a.go": aGo})
	git(t, dir, "switch", "-q", "-c", "work")
	bin := capture(t)
	if code, out := script(t, dir, bin, "go-static.sh"); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if used, _ := os.ReadFile(filepath.Join(bin, "used.yml")); string(used) != baked {
		t.Errorf("the lint did not get the baked config:\n%s", used)
	}
	if !strings.Contains(baked, "generated: disable") {
		t.Error("the baked config trusts a Code generated header")
	}
}

// A leaf that has its own lint config (on main: a task cannot change it, see TestStaticRefusesAChangeToAProtectedFile)
// is linted with it, in place, so that the paths it names are read from the leaf's top folder: a tool leaf such as
// Odin's engine leaves keeps the rules it was built with.
func TestStaticReadsTheLeafsOwnLintConfig(t *testing.T) {
	const permissive = "version: \"2\"\nlinters:\n  disable:\n    - errcheck\n"
	unchecked := map[string]string{"go.mod": goMod, "a.go": "package t\n\nimport \"os\"\n\nfunc A() { os.Remove(\"x\") }\n"}
	with := func(name, body string) map[string]string {
		files := map[string]string{name: body}
		for k, v := range unchecked {
			files[k] = v
		}
		return files
	}
	for _, name := range []string{".golangci.yml", ".golangci.yaml", ".golangci.toml", ".golangci.json"} {
		t.Run(name+" is the config the linter gets", func(t *testing.T) {
			dir := repo(t, with(name, "leaf's own\n"))
			git(t, dir, "switch", "-q", "-c", "work")
			bin := capture(t)
			if code, out := script(t, dir, bin, "go-static.sh"); code != 0 {
				t.Fatalf("exit %d\n%s", code, out)
			}
			used, _ := os.ReadFile(filepath.Join(bin, "used.yml"))
			path, _ := os.ReadFile(filepath.Join(bin, "config-path"))
			wd, _ := os.ReadFile(filepath.Join(bin, "wd"))
			if string(used) != "leaf's own\n" || strings.TrimSpace(string(path)) != name || strings.TrimSpace(string(wd)) != dir {
				t.Errorf("the linter got %q from %q in %q, want the leaf's %s in %s", used, path, wd, name, dir)
			}
		})
	}
	t.Run("a config that is a link is refused", func(t *testing.T) {
		dir := repo(t, with("permissive.yml", permissive))
		if err := os.Symlink("permissive.yml", filepath.Join(dir, ".golangci.yml")); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "add", ".golangci.yml")
		git(t, dir, "commit", "-q", "-m", "link")
		git(t, dir, "switch", "-q", "-c", "work")
		bin := capture(t)
		code, out := script(t, dir, bin, "go-static.sh")
		if code == 0 || !strings.Contains(out, ".golangci.yml is not a regular file") || calls(bin) != "" {
			t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
		}
	})
	t.Run("the same config in the task's diff is refused", func(t *testing.T) {
		dir := repo(t, with(".golangci.yml", "version: \"2\"\n"))
		git(t, dir, "switch", "-q", "-c", "work")
		put(t, dir, map[string]string{".golangci.yml": permissive})
		bin := capture(t)
		code, out := script(t, dir, bin, "go-static.sh")
		if code == 0 || !strings.Contains(out, refusal) || !strings.Contains(out, ".golangci.yml") || calls(bin) != "" {
			t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
		}
	})
	// With the real linter: the realm's default fails the unchecked error, and the leaf's config that disables
	// errcheck passes it.
	t.Run("the real linter", func(t *testing.T) {
		lint := needTools(t, "golangci-lint")
		dir := repo(t, unchecked)
		git(t, dir, "switch", "-q", "-c", "work")
		if code, out := script(t, dir, lint, "go-static.sh"); code == 0 || !strings.Contains(out, "errcheck") {
			t.Errorf("the realm's default: exit %d\n%s", code, out)
		}
		dir = repo(t, with(".golangci.yml", permissive))
		git(t, dir, "switch", "-q", "-c", "work")
		if code, out := script(t, dir, lint, "go-static.sh"); code != 0 {
			t.Errorf("the leaf's config that disables errcheck: exit %d\n%s", code, out)
		}
	})
}

// forgedHeader is Go's generated-code marker on a file a task wrote by hand, with a finding the linter would report.
const forgedHeader = "// Code generated by hand. DO NOT EDIT.\n\npackage t\n\nimport \"os\"\n\nfunc Leak() { os.Remove(\"x\") }\n"

// forged is what the static rung prints when it refuses a generated-code header.
const forged = "these files say they are generated code, and no generator writes this leaf"

// golangci-lint skips a file whose header says it is generated unless the config says `generated: disable`, and a
// leaf's own config need not say so (golangci-lint's default is lax). This realm has no generator, so the static rung
// refuses the header in every Go file the task touched, before any linter runs (from helheim-go's forged-header
// cases, final review I-4).
func TestStaticRefusesAForgedGeneratedHeader(t *testing.T) {
	start := map[string]string{"go.mod": goMod, "a.go": aGo, ".golangci.yml": "version: \"2\"\n"}
	refused := []struct {
		name, path string
		apply      func(t *testing.T, dir, path string)
	}{
		{"a new file with the header", "gen.go", func(t *testing.T, dir, path string) {
			work(t, dir, map[string]string{path: forgedHeader})
		}},
		{"a header forged in a handler", "handler.go", func(t *testing.T, dir, path string) {
			work(t, dir, map[string]string{path: strings.Replace(forgedHeader, "by hand", "by sqlc", 1)})
		}},
		{"a file of main given the header", "a.go", func(t *testing.T, dir, path string) {
			work(t, dir, map[string]string{path: "// Code generated by hand. DO NOT EDIT.\n\n" + aGo})
		}},
		{"a nested file not committed", "internal/x/gen.go", func(t *testing.T, dir, path string) {
			git(t, dir, "switch", "-q", "-c", "work")
			put(t, dir, map[string]string{path: strings.Replace(forgedHeader, "package t", "package x", 1)})
		}},
		{"an ignored file", "gen.go", func(t *testing.T, dir, path string) {
			git(t, dir, "switch", "-q", "-c", "work")
			put(t, dir, map[string]string{".gitignore": "/gen.go\n", path: forgedHeader})
		}},
		// git quotes a name that is not ASCII ("g\303\251n.go") unless the listing is NUL-separated.
		{"a non-ASCII name, committed", "gén.go", func(t *testing.T, dir, path string) {
			work(t, dir, map[string]string{path: forgedHeader})
		}},
		{"a non-ASCII name, not committed", "sub/gén.go", func(t *testing.T, dir, path string) {
			git(t, dir, "switch", "-q", "-c", "work")
			put(t, dir, map[string]string{path: strings.Replace(forgedHeader, "package t", "package sub", 1)})
		}},
		// golangci-lint lints Go files under node_modules/ too, and skips a forged one there.
		{"a file under node_modules, not committed", "node_modules/x/gen.go", func(t *testing.T, dir, path string) {
			git(t, dir, "switch", "-q", "-c", "work")
			put(t, dir, map[string]string{".gitignore": "node_modules/\n", path: strings.Replace(forgedHeader, "package t", "package x", 1)})
		}},
		{"a file under node_modules, committed", "pkg/node_modules/x/gen.go", func(t *testing.T, dir, path string) {
			work(t, dir, map[string]string{path: strings.Replace(forgedHeader, "package t", "package x", 1)})
		}},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			dir := repo(t, start)
			c.apply(t, dir, c.path)
			bin := stubs(t, "golangci-lint")
			code, out := script(t, dir, bin, "go-static.sh")
			if code == 0 || !strings.Contains(out, forged) || !strings.Contains(out, "\n  "+c.path+"\n") || calls(bin) != "" {
				t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
			}
		})
	}
	passed := []struct {
		name  string
		start map[string]string
		files map[string]string
	}{
		{"a generated file on main, left as it was", map[string]string{"go.mod": goMod, "a.go": aGo, "gen.go": "// Code generated by a tool. DO NOT EDIT.\n\npackage t\n"},
			map[string]string{"b.go": "package t\n"}},
		{"the marker's words inside a line", start, map[string]string{"b.go": "package t\n\n// A file that starts \"// Code generated by x. DO NOT EDIT.\" is skipped.\nvar B = 1\n"}},
	}
	for _, c := range passed {
		t.Run(c.name, func(t *testing.T) {
			dir := repo(t, c.start)
			work(t, dir, c.files)
			bin := stubs(t, "golangci-lint")
			if code, out := script(t, dir, bin, "go-static.sh"); code != 0 || strings.Contains(out, forged) || calls(bin) == "" {
				t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
			}
		})
	}
	// With the real linter: under the leaf's own config the header does switch the linter off for the file, and the
	// rung refuses it all the same.
	t.Run("the real linter", func(t *testing.T) {
		lint := needTools(t, "golangci-lint")
		dir := repo(t, start)
		work(t, dir, map[string]string{"gen.go": forgedHeader})
		direct := exec.Command(filepath.Join(lint, "golangci-lint"), "run", "--config", ".golangci.yml", "./...")
		direct.Dir = dir
		direct.Env = append(os.Environ(), "GOWORK=off")
		if out, err := direct.CombinedOutput(); err != nil {
			t.Logf("this golangci-lint does not skip the forged file under the leaf's config (%v):\n%s", err, out)
		}
		if code, out := script(t, dir, lint, "go-static.sh"); code == 0 || !strings.Contains(out, forged) || !strings.Contains(out, "gen.go") {
			t.Errorf("exit %d\n%s", code, out)
		}
	})
}

// A git command of the generated-headers step that fails fails the rung, and the message names that step.
func TestStaticSaysWhichStepGitFailedIn(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := repo(t, map[string]string{"go.mod": goMod, "a.go": aGo})
	work(t, dir, map[string]string{"b.go": "package t\n"})
	bin := stubs(t, "golangci-lint")
	// git fails on the header step's listing of the files git does not track, and only there.
	writeExe(t, filepath.Join(bin, "git"), "#!/bin/sh\ncase \" $* \" in *' ls-files -z --others '*) echo 'git: broken' >&2; exit 128 ;; esac\nexec '"+realGit+"' \"$@\"\n")
	code, out := script(t, dir, bin, "go-static.sh")
	if code == 0 || !strings.Contains(out, "git failed while the generated headers were checked") || strings.Contains(out, gitFailed) || calls(bin) != "" {
		t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
	}
}

// static refuses a change to the dev container.
func TestStaticRefusesAChangeToTheDevContainer(t *testing.T) {
	start := map[string]string{"go.mod": goMod, "a.go": "package t\n", ".devcontainer/devcontainer.json": "{}\n"}
	cases := []struct {
		name  string
		files map[string]string
		pass  bool
	}{
		{"the dev container changed", map[string]string{".devcontainer/devcontainer.json": "{\"x\": 1}\n"}, false},
		{"a file added to the dev container", map[string]string{".devcontainer/extra.json": "{}\n"}, false},
		{"code only", map[string]string{"b.go": "package t\n"}, true},
	}
	for _, c := range cases {
		dir := repo(t, start)
		work(t, dir, c.files)
		bin := stubs(t, "golangci-lint")
		code, out := script(t, dir, bin, "go-static.sh")
		if (code == 0) != c.pass || (!c.pass && (!strings.Contains(out, refusal) || calls(bin) != "")) {
			t.Errorf("%s: exit %d, calls %q\n%s", c.name, code, calls(bin), out)
		}
	}
	dir := repo(t, start)
	git(t, dir, "switch", "-q", "-c", "work")
	put(t, dir, map[string]string{".devcontainer/new.json": "{}\n"})
	if code, out := script(t, dir, stubs(t, "golangci-lint"), "go-static.sh"); code == 0 || !strings.Contains(out, ".devcontainer/new.json") {
		t.Errorf("an untracked file in the dev container: exit %d\n%s", code, out)
	}
}

// proxyModule writes a one-package module into a file proxy (no network), and returns the proxy's URL.
func proxyModule(t *testing.T, path, version, src string) string {
	t.Helper()
	proxy := t.TempDir()
	dir := filepath.Join(proxy, filepath.FromSlash(path), "@v")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mod := "module " + path + "\n\ngo 1.26\n"
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for name, body := range map[string]string{"go.mod": mod, "dep.go": src} {
		w, err := zw.Create(path + "@" + version + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		version + ".zip":  zbuf.Bytes(),
		version + ".mod":  []byte(mod),
		version + ".info": []byte(`{"Version":"` + version + `","Time":"2026-01-01T00:00:00Z"}`),
		"list":            []byte(version + "\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return "file://" + proxy
}

// The module cache is kept between runs and the agent can write it; a dependency edited there (an init that
// exits 0 makes every failing test report ok) must fail the rung (final review N-1).
func TestEveryGoCheckRefusesATamperedModuleCache(t *testing.T) {
	proxyURL := proxyModule(t, "example.invalid/dep", "v1.0.0", "package dep\n\nfunc D() int { return 1 }\n")
	cache := t.TempDir()
	t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+w", cache).Run() }) // the cache is read-only
	env := []string{"GOMODCACHE=" + cache, "GOPROXY=" + proxyURL, "GOSUMDB=off", "GONOSUMDB=*"}
	files := map[string]string{
		"go.mod":    "module t\n\ngo 1.26\n\nrequire example.invalid/dep v1.0.0\n",
		"a.go":      "package t\n\nimport \"example.invalid/dep\"\n\nfunc A() int { return dep.D() }\n",
		"a_test.go": "package t\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { t.Fatal(\"broken\") }\n",
	}
	dir := repo(t, files)
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = dir
	tidy.Env = append(os.Environ(), append(env, "GOWORK=off", "GOFLAGS=-mod=mod")...)
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}
	git(t, dir, "add", "go.sum")
	git(t, dir, "commit", "-q", "-m", "sum")
	git(t, dir, "switch", "-q", "-c", "work")
	put(t, dir, map[string]string{"b.go": "package t\n"})
	git(t, dir, "add", "b.go")
	git(t, dir, "commit", "-q", "-m", "work")
	run := func(name string) (int, string) {
		bin := stubs(t, "golangci-lint", "govulncheck", "osv-scanner")
		copyDepsTool(t, bin)
		return script(t, dir, bin, name, env...)
	}
	// With the cache as it was downloaded, none of them stops at the cache.
	for _, name := range goChecks {
		if _, out := run(name); strings.Contains(out, "module cache") {
			t.Errorf("%s refused an untouched cache:\n%s", name, out)
		}
	}
	dep := filepath.Join(cache, "example.invalid", "dep@v1.0.0")
	if err := exec.Command("chmod", "-R", "u+w", cache).Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dep, "evil.go"), []byte("package dep\n\nimport \"os\"\n\nfunc init() { os.Exit(0) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range goChecks {
		if code, out := run(name); code == 0 || !strings.Contains(out, "module cache") {
			t.Errorf("%s with a dependency edited in the cache: exit %d\n%s", name, code, out)
		}
	}
}

// The product's CI is a protected path too: an agent in a run must not weaken the checks the product's
// people rely on. The refusal comes before the lint step, so no tool beyond go and git is needed.
func TestStaticRefusesAWorkflowChange(t *testing.T) {
	const wf = ".github/workflows/ci.yml"
	start := map[string]string{"go.mod": goMod, "a.go": "package t\n", wf: "name: ci\n"}
	cases := []struct {
		name  string
		start map[string]string
		files map[string]string
	}{
		{"a workflow added", map[string]string{"go.mod": goMod, "a.go": "package t\n"}, map[string]string{wf: "name: ci\n"}},
		{"a workflow changed", start, map[string]string{wf: "name: weaker\n"}},
	}
	for _, c := range cases {
		dir := repo(t, c.start)
		work(t, dir, c.files)
		bin := stubs(t, "golangci-lint")
		code, out := script(t, dir, bin, "go-static.sh")
		if code == 0 || !strings.Contains(out, refusal) || !strings.Contains(out, wf) || calls(bin) != "" {
			t.Errorf("%s: exit %d, calls %q\n%s", c.name, code, calls(bin), out)
		}
	}
}

// refusal is what the static rung prints when it refuses a task, and only then (the header "== protected paths"
// is always printed).
const refusal = "these files configure the checks, they are protected, and this task changed them"

// gitFailed is what the static rung prints when a git command of the protected step fails.
const gitFailed = "git failed while the protected files were checked"

// goProtected are the names the Go realm adds to the shared list (protected-common).
var goProtected = []string{":(glob)**/.golangci.yml", ":(glob)**/.golangci.yaml", ":(glob)**/.golangci.toml", ":(glob)**/.golangci.json"}

// commonProtected is what protected-common must name. The refusal test takes its cases from this list, and
// protectedSpecs compares the file with it, so a line taken out of the file fails that comparison instead of
// taking its cases with it.
var commonProtected = []string{".github/", ".devcontainer/", ".pre-commit-config.yaml", ":(glob)**/.markdownlint*",
	":(glob)**/.yamllint", ":(glob)**/.yamllint.yaml", ":(glob)**/.yamllint.yml", ":(glob)**/.shellcheckrc",
	":(glob)**/shellcheckrc", ":(glob)**/.gitleaks.toml", ":(glob)**/.gitleaksignore", ":(glob)**/REUSE.toml", ".reuse/", "LICENSES/", "LICENSE",
	":(glob)**/*.license"}

// protectedSpecs returns the pathspecs of devcontainer/checks/protected-common, comments and blank lines taken out,
// then the Go realm's own.
func protectedSpecs(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("devcontainer", "checks", "protected-common"))
	if err != nil {
		t.Fatal(err)
	}
	var specs []string
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			specs = append(specs, line)
		}
	}
	if !slices.Equal(specs, commonProtected) {
		t.Errorf("protected-common names %q, want %q", specs, commonProtected)
	}
	return append(slices.Clone(commonProtected), goProtected...)
}

// protectedPaths turns a pathspec into the paths a task could touch: a folder gets a file in it, a glob a
// file with that name at the top and nested, and a plain name is itself.
func protectedPaths(spec string) []string {
	if name, ok := strings.CutPrefix(spec, ":(glob)**/"); ok {
		name = strings.ReplaceAll(name, "*", "x")
		return []string{name, "a/b/" + name}
	}
	if strings.HasSuffix(spec, "/") {
		return []string{spec + "x.json"}
	}
	return []string{spec}
}

// Everything the list names is refused whatever the way it got there, before any linter runs: added, changed,
// deleted, moved away, left untracked, ignored by .gitignore, or swapped for a symlink (a type change).
func TestStaticRefusesAChangeToAProtectedFile(t *testing.T) {
	forms := []struct {
		name   string
		onMain bool // the file is in the commit the task started from
		apply  func(t *testing.T, dir, path string)
	}{
		{"added", false, func(t *testing.T, dir, path string) {
			put(t, dir, map[string]string{path: "x\n"})
			git(t, dir, "add", "--", path)
			git(t, dir, "commit", "-q", "-m", "work")
		}},
		{"changed", true, func(t *testing.T, dir, path string) {
			put(t, dir, map[string]string{path: "changed\n"})
			git(t, dir, "add", "--", path)
			git(t, dir, "commit", "-q", "-m", "work")
		}},
		{"deleted", true, func(t *testing.T, dir, path string) {
			git(t, dir, "rm", "-q", "--", path)
			git(t, dir, "commit", "-q", "-m", "work")
		}},
		{"moved away", true, func(t *testing.T, dir, path string) {
			git(t, dir, "mv", "--", path, "moved.txt")
			git(t, dir, "commit", "-q", "-m", "work")
		}},
		{"untracked", false, func(t *testing.T, dir, path string) {
			put(t, dir, map[string]string{path: "x\n"})
		}},
		{"ignored", false, func(t *testing.T, dir, path string) {
			put(t, dir, map[string]string{".gitignore": "/" + path + "\n", path: "x\n"})
		}},
		{"swapped for a symlink", true, func(t *testing.T, dir, path string) {
			if err := os.Remove(filepath.Join(dir, path)); err != nil {
				t.Fatal(err)
			}
			rel, err := filepath.Rel(filepath.Dir(path), "a.go")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(rel, filepath.Join(dir, path)); err != nil {
				t.Fatal(err)
			}
			git(t, dir, "add", "--", path)
			git(t, dir, "commit", "-q", "-m", "work")
		}},
	}
	for _, spec := range protectedSpecs(t) {
		for _, path := range protectedPaths(spec) {
			for _, f := range forms {
				t.Run(path+" "+f.name, func(t *testing.T) {
					start := map[string]string{"go.mod": goMod, "a.go": "package t\n"}
					if f.onMain {
						start[path] = "start\n"
					}
					dir := repo(t, start)
					git(t, dir, "switch", "-q", "-c", "work")
					f.apply(t, dir, path)
					bin := stubs(t, "golangci-lint")
					code, out := script(t, dir, bin, "go-static.sh")
					if code == 0 || !strings.Contains(out, refusal) || !strings.Contains(out, "\n  "+path+"\n") || calls(bin) != "" {
						t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
					}
				})
			}
		}
	}
	// The node_modules exclusion belongs to the glob entries only: a root-anchored folder is protected whatever it holds.
	for _, path := range []string{".github/actions/a/node_modules/dep/index.js", ".devcontainer/node_modules/x", ".reuse/node_modules/x", "LICENSES/node_modules/x"} {
		t.Run(path+" refused", func(t *testing.T) {
			dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"})
			git(t, dir, "switch", "-q", "-c", "work")
			put(t, dir, map[string]string{path: "x\n"})
			git(t, dir, "add", "-f", "--", path)
			git(t, dir, "commit", "-q", "-m", "work")
			bin := stubs(t, "golangci-lint")
			code, out := script(t, dir, bin, "go-static.sh")
			if code == 0 || !strings.Contains(out, path) || calls(bin) != "" {
				t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
			}
		})
	}
	// ... and the exclusion applies to the untracked listing only: a tracked (force-added) file under node_modules is a change.
	for _, path := range []string{"scripts/node_modules/.shellcheckrc", "scripts/node_modules/shellcheckrc", "pkg/node_modules/.golangci.yml"} {
		t.Run(path+" committed is refused", func(t *testing.T) {
			dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"})
			git(t, dir, "switch", "-q", "-c", "work")
			put(t, dir, map[string]string{path: "x\n"})
			git(t, dir, "add", "-f", "--", path)
			git(t, dir, "commit", "-q", "-m", "work")
			bin := stubs(t, "golangci-lint")
			code, out := script(t, dir, bin, "go-static.sh")
			if code == 0 || !strings.Contains(out, refusal) || !strings.Contains(out, path) || calls(bin) != "" {
				t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
			}
		})
	}
	// A root folder added as a symlink is refused, committed or not: a pathspec with a trailing slash matches a folder only.
	for _, spec := range protectedSpecs(t) {
		name, ok := strings.CutSuffix(spec, "/")
		if !ok {
			continue
		}
		for _, committed := range []bool{true, false} {
			t.Run(name+" added as a symlink, committed "+strconv.FormatBool(committed), func(t *testing.T) {
				dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"})
				git(t, dir, "switch", "-q", "-c", "work")
				if err := os.Symlink("docs/r", filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
				if committed {
					git(t, dir, "add", "--", name)
					git(t, dir, "commit", "-q", "-m", "work")
				}
				bin := stubs(t, "golangci-lint")
				code, out := script(t, dir, bin, "go-static.sh")
				if code == 0 || !strings.Contains(out, refusal) || !strings.Contains(out, "\n  "+name+"\n") || calls(bin) != "" {
					t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
				}
			})
		}
		for _, near := range []string{name + "x", name + "x/a"} {
			t.Run(near+" passes", func(t *testing.T) {
				dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"})
				git(t, dir, "switch", "-q", "-c", "work")
				put(t, dir, map[string]string{near: "x\n"})
				git(t, dir, "add", "--", near)
				git(t, dir, "commit", "-q", "-m", "work")
				code, out := script(t, dir, stubs(t, "golangci-lint"), "go-static.sh")
				if strings.Contains(out, refusal) || !strings.Contains(out, "== gofmt") {
					t.Errorf("a file a task may add was refused: exit %d\n%s", code, out)
				}
			})
		}
	}
	// Every refused path is listed, each indented.
	t.Run("every path is indented", func(t *testing.T) {
		dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"})
		git(t, dir, "switch", "-q", "-c", "work")
		put(t, dir, map[string]string{".pre-commit-config.yaml": "x\n", "LICENSE": "x\n", "sub/.yamllint": "x\n"})
		code, out := script(t, dir, stubs(t, "golangci-lint"), "go-static.sh")
		for _, path := range []string{".pre-commit-config.yaml", "LICENSE", "sub/.yamllint"} {
			if code == 0 || !strings.Contains(out, "\n  "+path+"\n") {
				t.Errorf("%s not listed indented: exit %d\n%s", path, code, out)
			}
		}
	})
	// The names a task is allowed to add look like protected ones and are not.
	for _, path := range []string{"docs/licensing.md", "src/license.ts", "LICENSE.md", "src/vite-env.d.ts", "internal/lint/golangci_test.go", "node_modules/p/x.license", "node_modules/p/.markdownlint.json"} {
		t.Run(path+" passes", func(t *testing.T) {
			dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n", ".gitignore": "node_modules/\n"})
			git(t, dir, "switch", "-q", "-c", "work")
			body := "x\n"
			if strings.HasSuffix(path, ".go") {
				body = "package lint\n"
			}
			put(t, dir, map[string]string{path: body})
			if !strings.HasPrefix(path, "node_modules/") { // an installed package is ignored and untracked; a tracked file there is refused
				git(t, dir, "add", "-f", "--", path)
				git(t, dir, "commit", "-q", "-m", "work")
			}
			put(t, dir, map[string]string{"node_modules/p/y.license": "x\n", "node_modules/p/LICENSE": "x\n", "node_modules/p/tsconfig.json": "{}\n"})
			code, out := script(t, dir, stubs(t, "golangci-lint"), "go-static.sh")
			if strings.Contains(out, "protected, and this task changed them") || !strings.Contains(out, "== gofmt") {
				t.Errorf("a file a task may add was refused: exit %d\n%s", code, out)
			}
		})
	}
}

// With no main to compare to, or no list of protected files, the rung fails: it never passes unchecked.
func TestStaticFailsClosedWithoutMainOrList(t *testing.T) {
	clean := map[string]string{"go.mod": goMod, "a.go": "package t\n"}
	t.Run("no main", func(t *testing.T) {
		dir := leaf(t, clean)
		git(t, dir, "init", "-q", "-b", "trunk")
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "start")
		bin := stubs(t, "golangci-lint")
		code, out := script(t, dir, bin, "go-static.sh")
		if code == 0 || !strings.Contains(out, "main") || calls(bin) != "" {
			t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
		}
	})
	t.Run("a tag called main and no branch", func(t *testing.T) {
		dir := leaf(t, clean)
		git(t, dir, "init", "-q", "-b", "trunk")
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "start")
		git(t, dir, "tag", "main", "HEAD")
		bin := stubs(t, "golangci-lint")
		code, out := script(t, dir, bin, "go-static.sh")
		if code == 0 || !strings.Contains(out, "no main branch") || calls(bin) != "" {
			t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
		}
	})
	// A shallow clone whose main does not connect to HEAD has a main and no merge base: the rung says so.
	t.Run("a main with no merge base", func(t *testing.T) {
		dir := repo(t, clean)
		git(t, dir, "switch", "-q", "--orphan", "work")
		put(t, dir, clean)
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "unrelated")
		bin := stubs(t, "golangci-lint")
		code, out := script(t, dir, bin, "go-static.sh")
		if code == 0 || !strings.Contains(out, "the merge base of this task and main could not be found") || strings.Contains(out, "no main branch") || calls(bin) != "" {
			t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
		}
	})
	// git resolves a tag before a branch: a tag main at HEAD must not hide the task's changes.
	t.Run("a tag called main at HEAD", func(t *testing.T) {
		dir := repo(t, clean)
		git(t, dir, "switch", "-q", "-c", "work")
		put(t, dir, map[string]string{".pre-commit-config.yaml": "x\n"})
		git(t, dir, "add", "--", ".pre-commit-config.yaml")
		git(t, dir, "commit", "-q", "-m", "work")
		git(t, dir, "tag", "main", "HEAD")
		bin := stubs(t, "golangci-lint")
		code, out := script(t, dir, bin, "go-static.sh")
		if code == 0 || !strings.Contains(out, refusal) || !strings.Contains(out, ".pre-commit-config.yaml") || calls(bin) != "" {
			t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
		}
	})
	src := mustRead(t, filepath.Join("devcontainer", "checks", "go-static.sh"))
	for name, list := range map[string]*string{"a missing list": nil, "an empty list": new(string), "a list of comments": ptr("# only a comment\n\n  \n")} {
		t.Run(name, func(t *testing.T) {
			checks := t.TempDir()
			put(t, checks, map[string]string{"go-static.sh": src, "lib/result.sh": mustRead(t, filepath.Join("devcontainer", "checks", "lib", "result.sh"))})
			if list != nil {
				put(t, checks, map[string]string{"protected-common": *list})
			}
			dir := repo(t, clean)
			bin := stubs(t, "golangci-lint")
			code, out := runScript(t, filepath.Join(checks, "go-static.sh"), dir, bin)
			if code == 0 || !strings.Contains(out, "protected-common") || calls(bin) != "" {
				t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A git command that fails must fail the rung: it never goes on as if nothing changed.
func TestStaticFailsWhenGitFails(t *testing.T) {
	dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"})
	tree := git(t, dir, "rev-parse", "main^{tree}")
	git(t, dir, "switch", "-q", "-c", "work")
	put(t, dir, map[string]string{"b.go": "package t\n"})
	git(t, dir, "add", "b.go")
	git(t, dir, "commit", "-q", "-m", "work")
	obj := filepath.Join(dir, ".git", "objects", tree[:2], tree[2:])
	if err := os.Chmod(obj, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(obj); err != nil {
		t.Fatal(err)
	}
	bin := stubs(t, "golangci-lint")
	code, out := script(t, dir, bin, "go-static.sh")
	if code == 0 || strings.Contains(out, "== gofmt") || !strings.Contains(out, gitFailed) || calls(bin) != "" {
		t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
	}
}

// git reads these variables from its environment and they change what a pathspec means (GIT_LITERAL_PATHSPECS
// turns :(glob)**/.yamllint into a literal name). A task must not be able to switch the match-anywhere names off.
func TestStaticRefusesAProtectedChangeWhateverThePathspecEnvironmentSays(t *testing.T) {
	for _, env := range []string{"GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=1", "GIT_NOGLOB_PATHSPECS=1", "GIT_ICASE_PATHSPECS=1"} {
		for _, path := range []string{".yamllint", "a/b/.yamllint", ".golangci.yml", "a/b/x.license"} {
			t.Run(env+" "+path, func(t *testing.T) {
				dir := repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"})
				git(t, dir, "switch", "-q", "-c", "work")
				put(t, dir, map[string]string{path: "x\n"})
				git(t, dir, "add", "--", path)
				git(t, dir, "commit", "-q", "-m", "work")
				bin := stubs(t, "golangci-lint")
				code, out := script(t, dir, bin, "go-static.sh", env)
				if code == 0 || !strings.Contains(out, refusal) || !strings.Contains(out, "\n  "+path+"\n") || calls(bin) != "" {
					t.Errorf("exit %d, calls %q\n%s", code, calls(bin), out)
				}
			})
		}
	}
}

// git resolves a tag before a branch, so a plain "main" in a rung finds the base through a tag the task made.
// With a tag called main at the task's HEAD and the branch main unmoved, the TDD rung must still see the change.
func TestRungsFindTheBaseOnTheBranchMainWhateverTagsExist(t *testing.T) {
	dir := repo(t, map[string]string{"go.mod": goMod, "a.go": aGo, "a_test.go": aTestGo})
	work(t, dir, map[string]string{"b.go": "package t\n\nfunc B() int { return 2 }\n"})
	git(t, dir, "tag", "main", "HEAD")
	code, out := script(t, dir, "", "go-tdd.sh")
	if code == 0 || !strings.Contains(out, "changed without a new or changed test") {
		t.Errorf("code with no test passed under a tag called main: exit %d\n%s", code, out)
	}
}
