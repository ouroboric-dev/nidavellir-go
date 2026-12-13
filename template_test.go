// From helheim-go a964eba (template_test.go), for the tool template, with the test that it passes its own ladder.
package nidavellir

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// copyTemplate copies templates/<name> into a temp dir, where it is a module of its own, as it is in a
// product.
func copyTemplate(t *testing.T, name string) string {
	t.Helper()
	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("templates", name))); err != nil {
		t.Fatalf("templates/%s: %v", name, err)
	}
	return dst
}

func toolIn(t *testing.T, dir, tool string, args ...string) string {
	t.Helper()
	cmd := exec.Command(tool, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s in the template: %v\n%s", tool, strings.Join(args, " "), err, out)
	}
	return string(out)
}

func goIn(t *testing.T, dir string, args ...string) string { return toolIn(t, dir, "go", args...) }

// needModules downloads the template's modules, and skips the test when the module proxy can't be
// reached, unless YGG_REQUIRE_TEMPLATES is set (a CI that must not skip). It is the one place these
// tests need the network, and only on a machine that has not built the template before.
func needModules(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("go", "mod", "download")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		if os.Getenv("YGG_REQUIRE_TEMPLATES") != "" {
			t.Fatalf("go mod download: %v\n%s", err, out)
		}
		t.Skipf("the template's modules can't be downloaded (set YGG_REQUIRE_TEMPLATES to fail instead): %v", err)
	}
}

func TestTheToolTemplateBuildsAndPassesItsOwnTests(t *testing.T) {
	dir := copyTemplate(t, "tool")
	needModules(t, dir)
	if out := toolIn(t, dir, "gofmt", "-l", "."); out != "" {
		t.Errorf("not gofmt-clean:\n%s", out)
	}
	goIn(t, dir, "build", "./...")
	goIn(t, dir, "vet", "./...")
	goIn(t, dir, "test", "-race", "-count=1", "./...")
}

func TestATemplateCarriesWhatARepoOfTheFactoryNeeds(t *testing.T) {
	dir := copyTemplate(t, "tool")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("the template lacks %s: %v", name, err)
		}
		return string(b)
	}
	if lic := read("LICENSE"); !strings.HasPrefix(lic, "MIT License") {
		t.Errorf("LICENSE starts %q; a product may use a template under its own licence only if it is MIT", lic[:20])
	}
	agents := read("AGENTS.md")
	if n := strings.Count(agents, "\n"); n > 100 {
		t.Errorf("AGENTS.md is %d lines; a short file that points into docs, about 100 lines (spec §4.2)", n)
	}
	// The planners read the leaf's AGENTS.md as the realm's rules: module mode, the pinned siblings, test first.
	flat := strings.Join(strings.Fields(agents), " ")
	for _, want := range []string{"GOWORK=off", "pinned by version", "Test first", "Do not change the files that configure the checks"} {
		if !strings.Contains(flat, want) {
			t.Errorf("AGENTS.md lacks %q", want)
		}
	}
	for _, name := range []string{"go.mod", "main.go", "main_test.go", ".gitignore", ".golangci.yml"} {
		read(name)
	}
	if mod := read("go.mod"); strings.Contains(mod, "require") {
		t.Errorf("the template's go.mod requires a module; a tool starts on the standard library:\n%s", mod)
	}
}

// The unchanged template, as a leaf's main with a task's branch on it, passes every rung of the ladder. The tools the
// image has are used when this machine has them too, and stand-ins otherwise.
func TestTheTemplatePassesItsOwnLadder(t *testing.T) {
	dir := copyTemplate(t, "tool")
	needModules(t, dir)
	r := repo(t, readTree(t, dir))
	git(t, r, "switch", "-q", "-c", "work")
	bin := t.TempDir()
	for _, tool := range []string{"golangci-lint", "govulncheck", "osv-scanner"} {
		if p, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		t.Logf("%s is not installed here: a stand-in that passes runs instead", tool)
		writeExe(t, filepath.Join(bin, tool), "#!/bin/sh\nexit 0\n")
	}
	copyDepsTool(t, bin)
	for _, name := range append(slices.Clone(goChecks), "go-docs.sh") {
		if code, out := script(t, r, bin, name); code != 0 {
			t.Errorf("%s: exit %d\n%s", name, code, out)
		}
	}
}

// The one source of truth for the lint config is the baked one; the template carries an identical copy, as helheim-go's
// does, so that a new leaf starts with the realm's rules and `golangci-lint run` in it lints as the rung does.
func TestTheTemplatesLintConfigIsTheBakedOne(t *testing.T) {
	baked := mustRead(t, filepath.Join("devcontainer", "checks", "config", "golangci.yml"))
	if tmpl := mustRead(t, filepath.Join("templates", "tool", ".golangci.yml")); tmpl != baked {
		t.Error("templates/tool/.golangci.yml differs from devcontainer/checks/config/golangci.yml; the baked one is the source, copy it")
	}
	if strings.Contains(baked, "paths:") {
		t.Error("the baked config names paths")
	}
	if !strings.Contains(baked, "generated: disable") {
		t.Error("the baked config trusts a Code generated header")
	}
}
