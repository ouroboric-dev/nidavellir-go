//go:build ignore

// changedtests lists the tests that a change adds or changes, for the scoped form of go-unit.sh (scoped checks design,
// section 5.1). Run it in the leaf's top folder:
//
//	go run changedtests.go BASE FILE...
//
// BASE is a commit and each FILE a test file the change touches, as git names it. For each file it compares the
// top-level tests (Test, Fuzz and Example functions, with their doc comments) at BASE and at HEAD, and prints one line
// for each test that is new or whose text differs, as "DIR<TAB>NAME", and "DIR<TAB>*" when the file changed outside
// its tests (a helper, a constant, an import, or a file that holds no test) or does not parse, so the package must
// run whole. It uses the standard library only.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: go run changedtests.go BASE FILE...")
		os.Exit(2)
	}
	base := os.Args[1]
	for _, f := range os.Args[2:] {
		dir := path.Dir(f)
		after, err := exec.Command("git", "show", "HEAD:"+f).Output()
		if err != nil {
			fmt.Fprintf(os.Stderr, "changedtests: %s is not in HEAD: %v\n", f, err)
			os.Exit(1)
		}
		before, _ := exec.Command("git", "show", base+":"+f).Output() // a new file has none
		names, whole := compare(f, before, after, before != nil)
		if whole {
			fmt.Printf("%s\t*\n", dir)
			continue
		}
		for _, n := range names {
			fmt.Printf("%s\t%s\n", dir, n)
		}
	}
}

// compare returns the names of the tests of after that are new or differ from before, and whether the file changed
// outside its tests.
func compare(name string, before, after []byte, existed bool) (names []string, whole bool) {
	at, arest, ok := tests(name, after)
	if !ok {
		return nil, true
	}
	if !existed {
		if len(at) == 0 {
			return nil, true
		}
		return sorted(at, nil), false
	}
	bt, brest, ok := tests(name, before)
	if !ok || arest != brest {
		return nil, true
	}
	return sorted(at, bt), false
}

// sorted returns the names in at whose text is not the same in bt.
func sorted(at, bt map[string]string) []string {
	var out []string
	for n, text := range at {
		if old, had := bt[n]; !had || old != text {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// tests returns the text of each top-level test of src by name, and the rest of the file, with the whitespace of
// both made the same.
func tests(name string, src []byte) (map[string]string, string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, "", false
	}
	found := map[string]string{}
	var rest strings.Builder
	at := 0
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Body == nil || !isTest(fd.Name.Name) {
			continue
		}
		start := fd.Pos()
		if fd.Doc != nil {
			start = fd.Doc.Pos()
		}
		from, to := fset.Position(start).Offset, fset.Position(fd.End()).Offset
		rest.Write(src[at:from])
		found[fd.Name.Name] = squash(string(src[from:to]))
		at = to
	}
	rest.Write(src[at:])
	return found, squash(rest.String()), true
}

func isTest(name string) bool {
	for _, p := range []string{"Test", "Fuzz", "Example"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }
