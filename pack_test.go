// From helheim-go a964eba (pack_test.go), for a realm with no contract and no needs.
package nidavellir

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

// ladder is the check ladder of a tool leaf, in order (spec §3.8 of the change graph). The accept check of the
// acceptance stack is no rung of it.
var ladder = []string{"static", "unit", "tdd", "deps", "security", "docs"}

// Gungnir's pack loader accepts the pack, and the pack is spec §3.8's: the six checks of the ladder and accept, the
// tool template and the implementer prompt, no contract, no needs and no services, a stack built from devcontainer/
// and the egress of the Go proxy, its checksum database, the two vulnerability databases and the npm registry (the
// founder's ruling on the CG-T07 baseline: npm ci of a leaf's lock file, whose integrity hashes npm checks), and an
// acceptance stack on the same build.
func TestThePackLoads(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatalf("LoadPack() = %v", err)
	}
	if p.Name != "nidavellir-go" || p.Version != "0.1.0" || p.Graph != "" {
		t.Errorf("name %q, version %q, graph %q; want nidavellir-go 0.1.0, with no graph", p.Name, p.Version, p.Graph)
	}
	var checks []string
	for name := range p.Checks {
		checks = append(checks, name)
	}
	slices.Sort(checks)
	if want := slices.Sorted(slices.Values(append(slices.Clone(ladder), "accept"))); !slices.Equal(checks, want) {
		t.Errorf("the pack defines the checks %v, want exactly %v", checks, want)
	}
	r := p.Leaf
	if r == nil || r.Template != "templates/tool" || r.Implementer != "prompts/implementer.md" {
		t.Fatalf("leaf recipe = %+v", r)
	}
	if !slices.Equal(r.FirstCommit, []string{"LICENSE"}) {
		t.Errorf("leaf.first_commit = %v; the repo's first commit is the template's MIT licence", r.FirstCommit)
	}
	if !slices.Equal(r.Checks, ladder) {
		t.Errorf("the ladder is %v, want %v", r.Checks, ladder)
	}
	if r.Contract != "" || r.ContractCopy != nil || r.UI || r.Captures != "" || r.Renders != "" {
		t.Errorf("leaf recipe = %+v; a tool leaf owns no contract, keeps no copy and has no user interface", r)
	}
	if len(p.Needs) != 0 || len(p.Services) != 0 || len(p.Provides) != 0 {
		t.Errorf("needs %v, services %v, provides %v; a tool leaf needs no service", p.Needs, p.Services, p.Provides)
	}
	if p.Sandbox == nil || p.Sandbox.Build != "devcontainer" || p.Sandbox.Stack != "" {
		t.Fatalf("sandbox = %+v; the stack is built from devcontainer/", p.Sandbox)
	}
	if want := []string{"proxy.golang.org", "sum.golang.org", "vuln.go.dev", "api.osv.dev", "registry.npmjs.org"}; !slices.Equal(p.Sandbox.Egress, want) {
		t.Errorf("egress = %v, want %v", p.Sandbox.Egress, want)
	}
	ref, err := p.StackRef(".")
	if err != nil || !regexp.MustCompile(`^localhost/ygg-stack-nidavellir-go:[0-9a-f]{12}$`).MatchString(ref) {
		t.Errorf("StackRef() = %q, %v; the stack is built from devcontainer/", ref, err)
	}
	if !gungnir.ValidStack(ref) {
		t.Errorf("%q is not a stack a sandbox can start on", ref)
	}
	// The acceptance stack is the same image: the same build context, its last stage.
	if a := p.Sandbox.Acceptance; a == nil || a.Build != p.Sandbox.Build || a.Target != p.Sandbox.Target || a.Stack != "" {
		t.Errorf("sandbox.acceptance = %+v; accept runs on the same build as the ladder", a)
	}
	acc, err := p.AcceptanceRef(".")
	if err != nil || acc != strings.Replace(ref, "nidavellir-go:", "nidavellir-go-acceptance:", 1) {
		t.Errorf("AcceptanceRef() = %q, %v; want the stack's image under the acceptance name", acc, err)
	}
	if !slices.Equal(p.Checks["accept"], []string{"/opt/ygg/checks/accept-go.sh"}) {
		t.Errorf("accept = %v, want [/opt/ygg/checks/accept-go.sh]", p.Checks["accept"])
	}
	if _, err := os.Stat("graph.yaml"); !os.IsNotExist(err) {
		t.Errorf("graph.yaml: stat = %v; a run takes its graph from the graph pack it names, not from this realm", err)
	}
}

func TestEveryCheckRunsAScriptThatTheStackImageBakesIn(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	for name, argv := range p.Checks {
		if len(argv) != 1 || !strings.HasPrefix(argv[0], "/opt/ygg/checks/") {
			t.Errorf("check %s is %v; it must be one script in /opt/ygg/checks, which the agent cannot edit", name, argv)
			continue
		}
		st, err := os.Stat(filepath.Join("devcontainer", "checks", filepath.Base(argv[0])))
		if err != nil || st.Mode()&0o111 == 0 {
			t.Errorf("check %s names %s, which devcontainer/checks does not hold as an executable: %v", name, argv[0], err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join("devcontainer", "checks"))
	for _, e := range entries {
		// docs.sh is run by go-docs.sh, config/ is read by go-static.sh and go-deps.sh, protected-common is the list
		// go-static.sh reads, and lib/ holds the result library every check sources and the helper go-deps.sh runs
		used := e.Name() == "docs.sh" || e.Name() == "config" || e.Name() == "lib" || e.Name() == "protected-common"
		for _, argv := range p.Checks {
			used = used || filepath.Base(argv[0]) == e.Name()
		}
		if !used {
			t.Errorf("devcontainer/checks/%s is baked into the image and no check runs it", e.Name())
		}
	}
}

// Every check names itself in its typed result as the pack names it.
func TestEveryCheckNamesItselfAsThePackDoes(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	for name, argv := range p.Checks {
		s := mustRead(t, filepath.Join("devcontainer", "checks", filepath.Base(argv[0])))
		if !strings.Contains(s, "\nygg_start "+name+"\n") {
			t.Errorf("%s does not call ygg_start %s", argv[0], name)
		}
	}
}

// What nidavellir-go drops from helheim-go: no file the ladder, the prompt or the template is made of names a part
// of an API leaf.
func TestTheRealmHoldsNoAPIPart(t *testing.T) {
	words := regexp.MustCompile(`(?i)openapi|sqlc|oasdiff|vacuum|authz|cross-tenant|YGG_CONTRACT_SHA256|YGG_OPERATIONS|-tags integration|postgres|S3_`)
	for _, root := range []string{filepath.Join("devcontainer"), "prompts", "templates"} {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if m := words.FindString(mustRead(t, p)); m != "" {
				t.Errorf("%s names %q, a part of an API leaf", p, m)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheImplementerPromptTellsWhatTheFactoryChecksAndWhatNotToDo(t *testing.T) {
	text := mustRead(t, filepath.Join("prompts", "implementer.md"))
	scripts := map[string]string{}
	for _, f := range []string{"go-static.sh", "go-unit.sh"} {
		scripts[f] = mustRead(t, filepath.Join("devcontainer", "checks", f))
	}
	// What the prompt tells the implementer to run, or says the factory runs, is what the ladder runs.
	for cmd, script := range map[string]string{"gofmt -l .": "go-static.sh", "go vet ./...": "go-static.sh", "golangci-lint run": "go-static.sh",
		"go test -race ./...": "go-unit.sh"} {
		if !strings.Contains(text, cmd) || !strings.Contains(scripts[script], strings.Fields(cmd)[0]) {
			t.Errorf("the prompt and %s disagree about %q", script, cmd)
		}
	}
	// A leaf with no lint config of its own is linted with the realm's, baked into the image: the prompt names its path.
	if !strings.Contains(text, "golangci-lint run --config /opt/ygg/checks/config/golangci.yml") ||
		!strings.Contains(mustRead(t, filepath.Join("devcontainer", "Containerfile")), "COPY checks/ /opt/ygg/checks/") {
		t.Error("the prompt does not give the command that lints a leaf with no config of its own as the rung does")
	}
	for _, want := range []string{"AGENTS.md", "Test first", "Do not run `git commit`", ".devcontainer/", "Findings to fix", "GOWORK=off"} {
		if !strings.Contains(text, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}

// A task that disagrees with the leaf's rules (given-up-tasks GU-T04a, spec §9.4): the rules win, and the
// implementer names the disagreement in its answer, so a reviewer and the operator can see it.
func TestTheImplementerPromptSaysTheLeafsRulesWinOverTheTask(t *testing.T) {
	flat := strings.Join(strings.Fields(mustRead(t, filepath.Join("prompts", "implementer.md"))), " ")
	if want := "Where the task and `AGENTS.md` disagree, follow `AGENTS.md` and name the disagreement in your summary."; !strings.Contains(flat, want) {
		t.Errorf("the prompt lacks %q", want)
	}
}

// A task whose contract text and words disagree (review-loop RL-T15a, spec §9.4): the contract text wins, after the
// leaf's rules, and the implementer names the disagreement, so the order reads in one place: AGENTS.md, the task's
// contract text, the task's words.
func TestTheImplementerPromptSaysTheContractTextWinsOverTheTasksWords(t *testing.T) {
	flat := strings.Join(strings.Fields(mustRead(t, filepath.Join("prompts", "implementer.md"))), " ")
	rules := "Where the task and `AGENTS.md` disagree, follow `AGENTS.md` and name the disagreement in your summary."
	want := "Where the task's contract text and its words disagree, follow the contract text and name the disagreement in your summary."
	if !strings.Contains(flat, rules+" "+want) {
		t.Errorf("the prompt lacks %q right after the rule on AGENTS.md", want)
	}
}

// A tool leaf is a Go module that its siblings pin by version (spec §3.8): a change that needs a sibling's new code
// cannot be built in this leaf, so the implementer answers blocked and names it.
func TestTheImplementerPromptSaysASiblingsNewCodeIsBlocked(t *testing.T) {
	flat := strings.Join(strings.Fields(mustRead(t, filepath.Join("prompts", "implementer.md"))), " ")
	want := "This leaf is a Go module of its own, and its siblings are pinned by version in `go.mod`: a change that needs a sibling's new code cannot be built here. Answer `blocked`, and say which sibling and what code."
	if !strings.Contains(flat, want) {
		t.Errorf("the prompt lacks %q", want)
	}
}

// The guarded paths are helheim-go's (the checks and the image) and the pack, which names the checks: a pull request
// that changes one needs the founder's review (YG-HV-01), and no guardrail of the realm it was copied from is dropped.
func TestTheGuardrailsGuardTheChecksTheImageAndThePack(t *testing.T) {
	var guarded []string
	for _, line := range strings.Split(mustRead(t, "guardrails.yaml"), "\n") {
		if p, ok := strings.CutPrefix(strings.TrimSpace(line), "- path: "); ok {
			guarded = append(guarded, p)
		}
	}
	if want := []string{"devcontainer/checks/**", "devcontainer/Containerfile", "pack.yaml"}; !slices.Equal(guarded, want) {
		t.Errorf("guardrails.yaml guards %v, want %v", guarded, want)
	}
}

// A task's acceptance criteria are each proved by a test (the review of a run found two criteria with code and no
// test, while the tdd rung was green: it asks only that some new test fails on the commit the task started from).
func TestTheImplementerPromptAsksForATestOfEveryCriterionAndSaysWhichProvesWhich(t *testing.T) {
	flat := strings.Join(strings.Fields(mustRead(t, filepath.Join("prompts", "implementer.md"))), " ")
	for _, want := range []string{
		"for every acceptance criterion, a test of its own",
		"A criterion about a failure, a refusal or a clean-up is a criterion like any other",
		"delete, in your head, the code that meets it",
		"Your `summary` lists each criterion with the test that proves it",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}

// A session that runs the whole suite as one command is silent for minutes: the Odin leaf's suite takes over five
// minutes under -race in the sandbox, and a local model that ran it, as this prompt told it to, was ended by the
// adapter's silence guard as stalled, three attempts in a row. The factory's own unit check runs the whole suite
// after every attempt, so the session runs the packages it changed.
func TestTheImplementerPromptSendsTheSessionToTheChangedPackagesAndLeavesTheWholeSuiteToTheFactory(t *testing.T) {
	flat := strings.Join(strings.Fields(mustRead(t, filepath.Join("prompts", "implementer.md"))), " ")
	if strings.Contains(flat, "go test -race ./... # ") || strings.Contains(flat, "go test -race ./... golangci-lint") {
		t.Errorf("the prompt still lists the whole suite among the commands the session runs")
	}
	for _, want := range []string{
		"GOWORK=off go test -race ./path/to/changed/package/ -run TestName",
		"Do not run the whole suite yourself",
		"The factory runs the whole suite after every attempt (`GOWORK=off go test -race ./...`)",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}
