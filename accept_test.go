// The acceptance check (change graph spec §3.8): accept-go.sh builds and vets each listed Go leaf of a project's
// snapshot, as a module of its own.
package nidavellir

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitmodules lists the submodules of a snapshot, by path.
func gitmodules(paths ...string) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString("[submodule \"" + p + "\"]\n\tpath = " + p + "\n\turl = https://example.invalid/" + filepath.Base(p) + ".git\n")
	}
	return b.String()
}

// snapshot is a project's snapshot as the acceptance sandbox holds it: two listed Go leaves, a listed leaf that is
// not Go, a listed submodule that the snapshot left empty, an unlisted folder with a module that does not build, and
// a go.work at the root that holds none of the leaves (in workspace mode, the go command refuses each of them).
func snapshot(t *testing.T, b string) string {
	t.Helper()
	dir := leaf(t, map[string]string{
		".gitmodules":           gitmodules("engine/a", "engine/b", "engine/empty", "web"),
		"go.work":               "go 1.26\n\nuse ./other\n",
		"other/go.mod":          "module example.com/other\n\ngo 1.26\n",
		"engine/a/go.mod":       "module example.com/a\n\ngo 1.26\n",
		"engine/a/a.go":         "package a\n\n// A is one.\nfunc A() int { return 1 }\n",
		"engine/b/go.mod":       "module example.com/b\n\ngo 1.26\n",
		"engine/b/b.go":         b,
		"web/package.json":      "{}\n",
		"unlisted/go.mod":       "module example.com/unlisted\n\ngo 1.26\n",
		"unlisted/broken.go":    "package unlisted\n\nfunc Broken() int { return undefinedName }\n",
		"engine/empty/.keep-me": "",
	})
	// An unlisted submodule is an empty folder in the snapshot.
	if err := os.Remove(filepath.Join(dir, "engine", "empty", ".keep-me")); err != nil {
		t.Fatal(err)
	}
	return dir
}

const (
	bGo       = "package b\n\nimport \"fmt\"\n\n// B prints two.\nfunc B() { fmt.Println(2) }\n"
	bGoVet    = "package b\n\nimport \"fmt\"\n\n// B prints a string as a number.\nfunc B() { fmt.Printf(\"%d\\n\", \"two\") }\n"
	bGoBroken = "package b\n\n// B returns a name that is not there.\nfunc B() int { return missing }\n"
)

func TestAcceptBuildsEachListedGoLeaf(t *testing.T) {
	// The go.work at the root proves something only if the go command, in workspace mode, refuses a leaf.
	ws := snapshot(t, bGo)
	build := exec.Command("go", "build", "./...")
	build.Dir = filepath.Join(ws, "engine", "a")
	build.Env = append(os.Environ(), "GOWORK=", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err == nil {
		t.Fatalf("engine/a builds in workspace mode, so the go.work proves nothing:\n%s", out)
	}

	// Each run gives the caller's GOWORK as unset (auto): the script turns workspace mode off itself.
	run := func(t *testing.T, dir string, env ...string) (int, string, []string) {
		t.Helper()
		bin := t.TempDir()
		converterWrapper(t, bin)
		code, out, r := typed(t, dir, bin, "accept-go.sh", append([]string{"GOWORK="}, env...)...)
		if r == nil {
			t.Fatalf("no typed result: exit %d\n%s", code, out)
		}
		if r.Check != "accept" || r.ExitCode != code || r.Passed != (code == 0) {
			t.Errorf("result %+v for exit %d", r, code)
		}
		var msgs []string
		for _, f := range r.Failures {
			if f.Kind != "build" && !strings.Contains(f.Message, "module cache") {
				t.Errorf("failure %+v; a leaf that does not build or vet is a build failure", f)
			}
			msgs = append(msgs, f.Message)
		}
		return code, out, msgs
	}

	t.Run("two Go leaves pass", func(t *testing.T) {
		code, out, msgs := run(t, snapshot(t, bGo))
		if code != 0 || len(msgs) != 0 {
			t.Fatalf("exit %d, failures %q\n%s", code, msgs, out)
		}
		for _, want := range []string{"== engine/a", "== engine/b", "engine/empty: no go.mod, skipped", "web: no go.mod, skipped"} {
			if !strings.Contains(out, want) {
				t.Errorf("the log lacks %q\n%s", want, out)
			}
		}
		if strings.Contains(out, "unlisted") || strings.Contains(out, "go.work") {
			t.Errorf("the check built an unlisted folder or read the go.work:\n%s", out)
		}
	})

	t.Run("the second leaf fails go vet", func(t *testing.T) {
		code, out, msgs := run(t, snapshot(t, bGoVet))
		if code == 0 || len(msgs) != 1 {
			t.Fatalf("exit %d, failures %q\n%s", code, msgs, out)
		}
		if !strings.HasPrefix(msgs[0], "engine/b: go vet: ") || !strings.Contains(msgs[0], "Printf format %d has arg") {
			t.Errorf("the failure is %q; it names the leaf, the step and the first error", msgs[0])
		}
		if !strings.Contains(out, "== engine/a") {
			t.Errorf("engine/a was not checked:\n%s", out)
		}
	})

	t.Run("the second leaf does not build", func(t *testing.T) {
		code, out, msgs := run(t, snapshot(t, bGoBroken))
		if code == 0 || len(msgs) != 1 || !strings.HasPrefix(msgs[0], "engine/b: go build: ") || !strings.Contains(msgs[0], "undefined: missing") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})

	// Fail closed: an acceptance check that builds nothing passes nothing.
	t.Run("no listed Go leaf", func(t *testing.T) {
		dir := leaf(t, map[string]string{".gitmodules": gitmodules("web"), "web/package.json": "{}\n", "unlisted/go.mod": "module example.com/unlisted\n\ngo 1.26\n"})
		code, out, msgs := run(t, dir)
		if code == 0 || len(msgs) != 1 || !strings.Contains(msgs[0], "no listed leaf holds a go.mod") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})
	t.Run("no .gitmodules", func(t *testing.T) {
		code, out, msgs := run(t, leaf(t, map[string]string{"go.mod": goMod, "a.go": "package t\n"}))
		if code == 0 || len(msgs) != 1 || !strings.Contains(msgs[0], ".gitmodules") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})
	t.Run("a leaf path outside the snapshot", func(t *testing.T) {
		dir := snapshot(t, bGo)
		put(t, dir, map[string]string{".gitmodules": gitmodules("engine/a", "../outside")})
		code, out, msgs := run(t, dir)
		if code == 0 || len(msgs) != 1 || !strings.Contains(msgs[0], "../outside") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})
	t.Run("an absolute leaf path", func(t *testing.T) {
		dir := snapshot(t, bGo)
		put(t, dir, map[string]string{".gitmodules": gitmodules("engine/a", "/etc")})
		code, out, msgs := run(t, dir)
		if code == 0 || len(msgs) != 1 || !strings.Contains(msgs[0], "/etc, a path outside the snapshot") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})
	// git config exits above 1 when it cannot read the file: here, a .gitmodules that is not a config file.
	t.Run("an unreadable .gitmodules", func(t *testing.T) {
		dir := snapshot(t, bGo)
		put(t, dir, map[string]string{".gitmodules": "[submodule\n\tpath = engine/a\n"})
		code, out, msgs := run(t, dir)
		if code == 0 || len(msgs) != 1 || !strings.Contains(msgs[0], "could not read the leaf paths of .gitmodules") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})
	t.Run("a leaf that leads out through a link", func(t *testing.T) {
		dir := snapshot(t, bGo)
		outside := leaf(t, map[string]string{"go.mod": "module example.com/x\n\ngo 1.26\n"})
		if err := os.Symlink(outside, filepath.Join(dir, "engine", "x")); err != nil {
			t.Fatal(err)
		}
		put(t, dir, map[string]string{".gitmodules": gitmodules("engine/a", "engine/x")})
		code, out, msgs := run(t, dir)
		if code == 0 || len(msgs) != 1 || !strings.Contains(msgs[0], "engine/x leads outside the snapshot") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})
	// The module cache can be kept between runs: a dependency edited there fails the leaf, as in every rung.
	t.Run("a dependency edited in the module cache", func(t *testing.T) {
		proxyURL := proxyModule(t, "example.invalid/dep", "v1.0.0", "package dep\n\n// D is one.\nfunc D() int { return 1 }\n")
		cache := t.TempDir()
		t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+w", cache).Run() }) // the cache is read-only
		env := []string{"GOMODCACHE=" + cache, "GOPROXY=" + proxyURL, "GOSUMDB=off", "GONOSUMDB=*"}
		dir := snapshot(t, bGo)
		put(t, dir, map[string]string{
			"engine/b/go.mod": "module example.com/b\n\ngo 1.26\n\nrequire example.invalid/dep v1.0.0\n",
			"engine/b/b.go":   "package b\n\nimport \"example.invalid/dep\"\n\n// B is D.\nfunc B() int { return dep.D() }\n",
		})
		tidy := exec.Command("go", "mod", "tidy")
		tidy.Dir = filepath.Join(dir, "engine", "b")
		tidy.Env = append(os.Environ(), append(env, "GOWORK=off", "GOFLAGS=-mod=mod")...)
		if out, err := tidy.CombinedOutput(); err != nil {
			t.Fatalf("go mod tidy: %v\n%s", err, out)
		}
		if code, out, msgs := run(t, dir, env...); code != 0 {
			t.Fatalf("an untouched cache: exit %d, failures %q\n%s", code, msgs, out)
		}
		if err := exec.Command("chmod", "-R", "u+w", cache).Run(); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(cache, "example.invalid", "dep@v1.0.0"), map[string]string{"evil.go": "package dep\n\n// E is new.\nvar E = 1\n"})
		code, out, msgs := run(t, dir, env...)
		if code == 0 || len(msgs) != 1 || !strings.HasPrefix(msgs[0], "engine/b: the module cache does not match go.sum") {
			t.Errorf("exit %d, failures %q\n%s", code, msgs, out)
		}
	})
}
