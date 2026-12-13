// The baseline (change graph spec §3.8): the ladder passes on each of the four engine leaves at the commits the
// umbrella records. scripts/baseline.sh runs it in the realm's image on a real container engine.
package nidavellir

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// engineLeaves are the leaves the baseline runs the ladder on, in the umbrella's engine/ folder.
var engineLeaves = []string{"gungnir", "odin", "gleipnir", "jormungandr"}

// baseline runs scripts/baseline.sh with the umbrella and the extra environment, and returns its exit code and output.
func baseline(t *testing.T, ctx context.Context, umbrella string, env ...string) (int, string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, "bash", filepath.Join("scripts", "baseline.sh"), umbrella)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	}
	if err != nil {
		t.Fatalf("baseline.sh: %v\n%s", err, out)
	}
	return 0, string(out)
}

// containerEngine returns the engine that answers (podman first, then docker), or why there is none.
func containerEngine() (string, string) {
	for _, name := range []string{"podman", "docker"} {
		p, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = exec.CommandContext(ctx, p, "info").Run()
		cancel()
		if err == nil {
			return name, ""
		}
		return "", name + " info failed: " + err.Error()
	}
	return "", "neither podman nor docker is on PATH"
}

// The ladder the baseline runs is the pack's: its leaf.checks, each by the script the pack names. The baseline says so
// before it does anything else, and it never fetches: a commit the umbrella records that the leaf's own repo does not
// hold stops it, before any container starts. So does a leaf the umbrella records no commit for.
func TestTheBaselineRunsThePacksLadderAndNeverFetches(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	umbrella := t.TempDir()
	git(t, umbrella, "init", "-q", "-b", "main")
	for _, l := range engineLeaves[:3] {
		sub := repoIn(t, filepath.Join(umbrella, "engine", l), map[string]string{"go.mod": "module example.com/" + l + "\n\ngo 1.26\n"})
		sha := git(t, sub, "rev-parse", "HEAD")
		if l == "odin" {
			sha = strings.Repeat("1", 40)
		}
		git(t, umbrella, "update-index", "--add", "--cacheinfo", "160000,"+sha+",engine/"+l)
	}
	git(t, umbrella, "commit", "-q", "-m", "pins")
	bin := stubs(t, "podman", "docker")
	ctx := context.Background()
	code, out := baseline(t, ctx, umbrella, "PATH="+bin+":"+os.Getenv("PATH"))
	if code == 0 || !strings.Contains(out, "engine/odin") || !strings.Contains(out, strings.Repeat("1", 40)) || !strings.Contains(out, "not in the local object store") {
		t.Errorf("a recorded commit the leaf does not hold: exit %d\n%s", code, out)
	}
	if !strings.Contains(out, "engine/jormungandr: the umbrella records no commit") {
		t.Errorf("a leaf the umbrella records no commit for is not named:\n%s", out)
	}
	if c := calls(bin); c != "" {
		t.Errorf("a container engine was called before the commits were checked: %q", c)
	}
	if !strings.Contains(out, "ladder: "+strings.Join(p.Leaf.Checks, " ")+"\n") {
		t.Errorf("the baseline does not run the pack's ladder %v:\n%s", p.Leaf.Checks, out)
	}
	for _, rung := range p.Leaf.Checks {
		if want := "  " + rung + ": " + p.Checks[rung][0] + "\n"; !strings.Contains(out, want) {
			t.Errorf("the baseline does not run %q", strings.TrimSpace(want))
		}
	}
}

// The real baseline: every rung of the ladder on the four engine leaves, in the realm's image. It needs YGG_UMBRELLA
// (a yggdrasil checkout, read only) and a container engine that answers, and is skipped otherwise. It builds the
// image and downloads the leaves' modules, so give it time: go test -run TestTheBaselinePassesOnTheEngineLeaves
// -timeout 90m -v. Set YGG_BASELINE_IMAGE to an image already built from devcontainer/ to skip the build, and
// YGG_BASELINE_TMP to a folder the engine sees under the same path when it runs in another machine (see the script).
func TestTheBaselinePassesOnTheEngineLeaves(t *testing.T) {
	umbrella := os.Getenv("YGG_UMBRELLA")
	if umbrella == "" {
		t.Skip("YGG_UMBRELLA does not name a yggdrasil checkout")
	}
	for _, l := range engineLeaves {
		if _, err := os.Stat(filepath.Join(umbrella, "engine", l, "go.mod")); err != nil {
			t.Skipf("YGG_UMBRELLA=%s is not a yggdrasil checkout with its engine leaves: %v", umbrella, err)
		}
	}
	engine, why := containerEngine()
	if engine == "" {
		t.Skipf("no container engine answers: %s", why)
	}
	ctx := context.Background()
	if d, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, d.Add(-time.Minute))
		defer cancel()
	}
	code, out := baseline(t, ctx, umbrella, "YGG_CONTAINER_ENGINE="+engine)
	t.Logf("baseline.sh %s (exit %d):\n%s", umbrella, code, out)
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range engineLeaves {
		for _, rung := range p.Leaf.Checks {
			// tdd, on a leaf with no change, checks nothing, and its line must say so; no other rung may.
			line := "PASS " + l + " " + rung
			if rung == "tdd" {
				line += " (nothing to check: no change)"
			}
			if n := strings.Count(out, "\n"+line+"\n"); n != 1 {
				t.Errorf("%s %s: %d lines %q, want 1", l, rung, n, line)
			}
		}
	}
	if code != 0 || strings.Contains(out, "\nFAIL ") {
		t.Errorf("the baseline failed (exit %d)", code)
	}
}

// A rung that passed having checked nothing says so: tdd on a leaf with no change prints the line below, and its PASS
// line must carry it. This runs the script's own classifier, with no container.
func TestTheBaselineSaysWhenAPassingRungCheckedNothing(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	idle := write("idle.log", "go: downloading x\ntdd: no Go code changed\n")
	ran := write("ran.log", "tdd: 3 tests ran\n")
	quoted := write("quoted.log", "note: tdd: no Go code changed here\n")
	for _, c := range []struct{ log, want string }{
		{idle, "PASS gungnir tdd (nothing to check: no change)"},
		{ran, "PASS gungnir tdd"},
		{quoted, "PASS gungnir tdd"},
	} {
		out, err := exec.Command("bash", "-c", `. scripts/baseline.sh && pass_line gungnir tdd "$1"`, "bash", c.log).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != c.want {
			t.Errorf("%s: %v, %q, want %q", filepath.Base(c.log), err, out, c.want)
		}
	}
}
