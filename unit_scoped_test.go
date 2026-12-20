package nidavellir

import (
	"strings"
	"testing"
)

// The scoped form of the unit check (scoped checks design, section 5.1): with YGG_CHECK_SCOPE=changed it compiles every
// test binary, runs the tests the work added or changed, and runs the packages the leaf lists as guards, whole. Unset,
// empty or "full" it is the check as it was.

const (
	oldBrokenTest = "\nfunc TestOld(t *testing.T) { t.Fatal(\"old broken\") }\n"
	newTest       = "\nfunc TestNew(t *testing.T) {}\n"
	changed       = "YGG_CHECK_SCOPE=changed"
)

// scopedLeaf is a git leaf on main with TestA passing and TestOld failing, so a run that reaches TestOld fails.
func scopedLeaf(t *testing.T, extra map[string]string) string {
	t.Helper()
	files := map[string]string{"go.mod": goMod, "a.go": aGo, "a_test.go": aTestGo + oldBrokenTest}
	for k, v := range extra {
		files[k] = v
	}
	return repo(t, files)
}

func TestUnitScopedRunsTheTestsTheWorkAddsAndLeavesTheOthersAlone(t *testing.T) {
	dir := scopedLeaf(t, nil)
	work(t, dir, map[string]string{"a_test.go": aTestGo + oldBrokenTest + newTest})
	code, out := script(t, dir, "", "go-unit.sh", changed)
	if code != 0 {
		t.Errorf("scoped, with a failing test the work did not touch: exit %d\n%s", code, out)
	}
	if !strings.Contains(out, "scope changed") {
		t.Errorf("the log does not say which form ran:\n%s", out)
	}
	if code, out := script(t, dir, "", "go-unit.sh"); code == 0 || !strings.Contains(out, "old broken") {
		t.Errorf("unset, the full form must reach the failing test: exit %d\n%s", code, out)
	}
}

func TestUnitScopedRunsATestTheWorkChanged(t *testing.T) {
	dir := scopedLeaf(t, nil)
	broken := "package t\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tt.Fatal(\"changed broken\")\n}\n" + oldBrokenTest
	work(t, dir, map[string]string{"a_test.go": broken})
	code, out := script(t, dir, "", "go-unit.sh", changed)
	if code == 0 || !strings.Contains(out, "changed broken") {
		t.Errorf("a changed test that fails: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "old broken") {
		t.Errorf("the test the work did not touch ran:\n%s", out)
	}
}

func TestUnitScopedRunsTheWholePackageOfATestFileWhoseChangeNamesNoTest(t *testing.T) {
	start := map[string]string{"go.mod": goMod, "a.go": aGo, "a_test.go": aTestGo + oldBrokenTest + "\nconst unit = 1\n"}
	dir := repo(t, start)
	work(t, dir, map[string]string{"a_test.go": aTestGo + oldBrokenTest + "\nconst unit = 2\n"})
	if code, out := script(t, dir, "", "go-unit.sh", changed); code == 0 || !strings.Contains(out, "old broken") {
		t.Errorf("a test file changed outside any test: its package must run whole: exit %d\n%s", code, out)
	}
}

func TestUnitScopedRunsEveryGuardPackageWhole(t *testing.T) {
	guard := map[string]string{
		"guard/guard.go":      "package guard\n",
		"guard/guard_test.go": "package guard\n\nimport \"testing\"\n\nfunc TestGuard(t *testing.T) { t.Fatal(\"guard broken\") }\n",
	}
	clean := map[string]string{"go.mod": goMod, "a.go": aGo, "a_test.go": aTestGo}
	for k, v := range guard {
		clean[k] = v
	}
	noList := repo(t, clean)
	work(t, noList, map[string]string{"a_test.go": aTestGo + newTest})
	if code, out := script(t, noList, "", "go-unit.sh", changed); code != 0 {
		t.Errorf("without a guard list the failing package is not run: exit %d\n%s", code, out)
	}

	clean[".ygg/unit-guards"] = "# the packages whose tests read others' files\n\n./guard\n"
	listed := repo(t, clean)
	work(t, listed, map[string]string{"a_test.go": aTestGo + newTest})
	if code, out := script(t, listed, "", "go-unit.sh", changed); code == 0 || !strings.Contains(out, "guard broken") {
		t.Errorf("a listed guard package must run whole: exit %d\n%s", code, out)
	}

	clean[".ygg/unit-guards"] = "guard\n"
	bare := repo(t, clean)
	work(t, bare, map[string]string{"a_test.go": aTestGo + newTest})
	if code, out := script(t, bare, "", "go-unit.sh", changed); code == 0 || !strings.Contains(out, "guard broken") {
		t.Errorf("a guard written without ./ must run too: exit %d\n%s", code, out)
	}
}

func TestUnitScopedFailsOnAGuardPackageThatDoesNotExist(t *testing.T) {
	dir := scopedLeaf(t, map[string]string{".ygg/unit-guards": "nowhere\n"})
	work(t, dir, map[string]string{"a_test.go": aTestGo + oldBrokenTest + newTest})
	if code, out := script(t, dir, "", "go-unit.sh", changed); code == 0 || !strings.Contains(out, "nowhere") {
		t.Errorf("a listed package that is not there: exit %d\n%s", code, out)
	}
}

func TestUnitScopedCompilesThePackagesTheWorkDidNotTouch(t *testing.T) {
	start := map[string]string{
		"go.mod":      goMod,
		"a.go":        aGo,
		"a_test.go":   aTestGo,
		"b/b.go":      "package b\n\nimport \"t\"\n\nfunc B() int { return t.A() }\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) { if B() != 1 { t.Fatal(\"B\") } }\n",
	}
	dir := repo(t, start)
	work(t, dir, map[string]string{
		"a.go":      "package t\n\nfunc A2() int { return 1 }\n",
		"a_test.go": strings.ReplaceAll(aTestGo, "A()", "A2()"),
	})
	code, out := script(t, dir, "", "go-unit.sh", changed)
	if code == 0 || !strings.Contains(out, "undefined") {
		t.Errorf("a rename that breaks the compile of a package the work did not touch: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "FAIL: Test") || strings.Contains(out, "--- FAIL") {
		t.Errorf("the compile step must stop before a test runs:\n%s", out)
	}
}

func TestUnitScopedPassesAChangeWithNoGoFileOnTheCompile(t *testing.T) {
	dir := scopedLeaf(t, nil)
	work(t, dir, map[string]string{"README.md": "# T\n"})
	if code, out := script(t, dir, "", "go-unit.sh", changed); code != 0 {
		t.Errorf("a change with no Go file: exit %d\n%s", code, out)
	}
}

func TestUnitScopedNeedsAMainToCompareWith(t *testing.T) {
	dir := leaf(t, map[string]string{"go.mod": goMod, "a.go": aGo, "a_test.go": aTestGo})
	if code, out := script(t, dir, "", "go-unit.sh", changed); code == 0 || !strings.Contains(out, "no main") {
		t.Errorf("a leaf with no git and no main: exit %d\n%s", code, out)
	}
}

func TestUnitFormVariableTakesFullEmptyAndChangedOnly(t *testing.T) {
	dir := scopedLeaf(t, nil)
	work(t, dir, map[string]string{"a_test.go": aTestGo + oldBrokenTest + newTest})
	for _, v := range []string{"", "YGG_CHECK_SCOPE=", "YGG_CHECK_SCOPE=full"} {
		var env []string
		if v != "" {
			env = []string{v}
		}
		if code, out := script(t, dir, "", "go-unit.sh", env...); code == 0 || !strings.Contains(out, "old broken") {
			t.Errorf("%q is the full form, which reaches the failing test: exit %d\n%s", v, code, out)
		}
	}
	code, out := script(t, dir, "", "go-unit.sh", "YGG_CHECK_SCOPE=wide")
	if code == 0 || !strings.Contains(out, "wide") {
		t.Errorf("an unknown form must fail and name it: exit %d\n%s", code, out)
	}
}

func TestUnitScopedWritesATypedResultForAPassAndAFail(t *testing.T) {
	bin := t.TempDir()
	converterWrapper(t, bin)
	pass := scopedLeaf(t, nil)
	work(t, pass, map[string]string{"a_test.go": aTestGo + oldBrokenTest + newTest})
	code, out, res := typed(t, pass, bin, "go-unit.sh", changed)
	if code != 0 || res == nil || !res.Passed {
		t.Fatalf("a scoped pass: exit %d, result %+v\n%s", code, res, out)
	}
	fail := scopedLeaf(t, nil)
	broken := "package t\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tt.Fatal(\"changed broken\")\n}\n" + oldBrokenTest
	work(t, fail, map[string]string{"a_test.go": broken})
	code, out, res = typed(t, fail, bin, "go-unit.sh", changed)
	if code == 0 || res == nil || res.Passed || len(res.Failures) == 0 {
		t.Fatalf("a scoped fail: exit %d, result %+v\n%s", code, res, out)
	}
}
