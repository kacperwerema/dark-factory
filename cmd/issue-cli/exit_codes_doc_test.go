package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// exitCodeTable is docs/CLI/overview.md's "### Exit codes" table: for each
// command column, the codes whose cell is filled (not "—").
type exitCodeTable struct {
	commands []string
	codes    []int
	// documented[command][code] is the cell's text; a "—" cell is absent.
	documented map[string]map[int]string
}

var exitCodeHeaderCmdRE = regexp.MustCompile("`([a-z][a-z-]*)`")

// parseExitCodeTable reads the one "### Exit codes" section of the CLI
// overview. It fails when the section is missing or doubled, or a code has
// more than one row.
func parseExitCodeTable(t *testing.T, doc string) exitCodeTable {
	t.Helper()
	if n := strings.Count(doc, "\n### Exit codes\n"); n != 1 {
		t.Fatalf(`docs/CLI/overview.md has %d "### Exit codes" sections, want exactly one`, n)
	}
	section := doc[strings.Index(doc, "\n### Exit codes\n")+1:]
	section = strings.TrimPrefix(section, "### Exit codes\n")
	if end := strings.Index(section, "\n#"); end >= 0 {
		section = section[:end]
	}
	tbl := exitCodeTable{documented: map[string]map[int]string{}}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		if cells[0] == "Code" {
			for _, c := range cells[1:] {
				m := exitCodeHeaderCmdRE.FindStringSubmatch(c)
				if m == nil {
					t.Fatalf("Exit codes header cell %q names no `command`", c)
				}
				tbl.commands = append(tbl.commands, m[1])
				tbl.documented[m[1]] = map[int]string{}
			}
			continue
		}
		code, err := strconv.Atoi(cells[0])
		if err != nil {
			continue // the |:--| separator
		}
		if slices.Contains(tbl.codes, code) {
			t.Fatalf("Exit codes table names code %d twice", code)
		}
		tbl.codes = append(tbl.codes, code)
		if len(cells)-1 != len(tbl.commands) {
			t.Fatalf("Exit codes row %d has %d cells for %d commands: %q", code, len(cells)-1, len(tbl.commands), line)
		}
		for i, c := range cells[1:] {
			if c != "—" {
				tbl.documented[tbl.commands[i]][code] = c
			}
		}
	}
	if len(tbl.commands) == 0 {
		t.Fatal("Exit codes section has no table")
	}
	return tbl
}

// undocumentedExit says what is wrong when command exited with got, or ""
// when the table documents that code for that command.
func (tbl exitCodeTable) undocumentedExit(command string, got int) string {
	cells, ok := tbl.documented[command]
	if !ok {
		return fmt.Sprintf("%s has no column in docs/CLI/overview.md#exit-codes", command)
	}
	if _, ok := cells[got]; !ok {
		return fmt.Sprintf("%s exited %d, which its column in docs/CLI/overview.md#exit-codes leaves out (documented: %v)", command, got, tbl.codesOf(command))
	}
	return ""
}

func (tbl exitCodeTable) codesOf(command string) []int {
	var out []int
	for _, c := range tbl.codes {
		if _, ok := tbl.documented[command][c]; ok {
			out = append(out, c)
		}
	}
	return out
}

func readCLIOverview(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "CLI", "overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}

// exitCase runs one command on its own fixture and returns its error.
type exitCase struct {
	code int
	name string
	run  func(t *testing.T) error
}

// exitCodeCases is one case per documented exit code of each command in
// the table, each on a fixture.
func exitCodeCases() map[string][]exitCase {
	start := func(approval string, args ...string) func(t *testing.T) error {
		return func(t *testing.T) error {
			proj, _ := makeGateFixture(t, "backlog", approval, true)
			ctx, _, _ := newTestContext(proj, false)
			return runStart(ctx, append([]string{"cli/sample"}, args...))
		}
	}
	transition := func(approval string, args ...string) func(t *testing.T) error {
		return func(t *testing.T) error {
			proj, _ := makeGateFixture(t, "in progress", approval, true)
			ctx, _, _ := newTestContext(proj, false)
			return runTransition(ctx, append([]string{"cli/sample", "--to", "done"}, args...))
		}
	}
	checkScript := func(script string, args ...string) func(t *testing.T) error {
		return func(t *testing.T) error {
			proj, dir := makeCheckScriptFixture(t, "")
			if script != "" {
				writeCheckScript(t, dir, "lead-tab", checkSlug, script)
			}
			ctx, _, _ := newTestContext(proj, false)
			return runCheckScript(ctx, append([]string{checkSlug}, args...))
		}
	}
	ship := func(setup func(t *testing.T, root string) []string) func(t *testing.T) error {
		return func(t *testing.T) error {
			proj, _, root, _ := shipFixture(t)
			args := setup(t, root)
			ctx, _, _ := newTestContext(proj, false)
			return runShip(ctx, args)
		}
	}
	const pass = "echo 'validate: PASS'"
	dispatch := func(args ...string) func(t *testing.T) error {
		return func(t *testing.T) error {
			proj := makeGateProject(t)
			captureStart(t, "dispatched")
			ctx, _, _ := newTestContext(proj, false)
			return runDispatch(ctx, args)
		}
	}
	return map[string][]exitCase{
		"start": {
			{0, "approved", start("in progress")},
			{1, "approval missing", start("")},
			{2, "removed --wait", start("in progress", "--wait")},
		},
		"transition": {
			{0, "approved", transition("done")},
			{1, "approval missing", transition("")},
			{2, "unknown flag", transition("done", "--no-such-flag")},
		},
		"check-script": {
			{0, "passing script", checkScript("step TP3 ok\nexpect true fine\nsummary\n", "lead-tab")},
			{1, "none found while owed", checkScript("")},
			{2, "flag without its value", checkScript("", "--new")},
			{130, "owner stopped", checkScript("exit 130\n", "lead-tab")},
		},
		"ship": {
			{0, "landed", ship(func(*testing.T, string) []string { return []string{"--check", pass} })},
			{1, "ff refused", ship(func(t *testing.T, root string) []string {
				// An uncommitted feature.txt in the main checkout blocks the fast-forward.
				os.WriteFile(filepath.Join(root, "feature.txt"), []byte("dirty\n"), 0o644)
				git(t, root, "add", "feature.txt")
				return []string{"--check", pass}
			})},
			{2, "unknown flag", ship(func(*testing.T, string) []string { return []string{"--no-such-flag"} })},
			{3, "landed but red", ship(func(t *testing.T, root string) []string {
				// The first full check moves main and passes; the re-check
				// after the re-merge passes; the check on the landed tree fails.
				count := filepath.Join(t.TempDir(), "runs")
				check := fmt.Sprintf(`n=$(cat %[1]q 2>/dev/null || echo 0); n=$((n+1)); echo $n > %[1]q; `+
					`if [ $n -eq 1 ]; then echo m > %[2]q/m.txt && git -C %[2]q add m.txt && git -C %[2]q commit -q -m 'feat: main moved' && echo 'validate: PASS'; `+
					`else echo 'validate: FAIL (test)'; exit 1; fi`, count, root)
				return []string{"--check", check, "--recheck", "true"}
			})},
		},
		"dispatch": {
			{0, "started", dispatch("loner", "--quote", "start loner")},
			{1, "reprompt with no worker", func(t *testing.T) error {
				proj := makeGateProject(t)
				orig := repromptWorker
				repromptWorker = agentrun.Reprompt
				t.Cleanup(func() { repromptWorker = orig })
				ctx, _, _ := newTestContext(proj, false)
				return runDispatch(ctx, []string{"loner", "--reprompt", "--quote", "re-send it"})
			}},
			{2, "no --quote", dispatch("loner")},
			{3, "waiting on a gate", dispatch("ui/child", "--quote", "start child")},
		},
	}
}

// TestExitCodesMatchTheDocs holds the commands to the one Exit codes table
// in docs/CLI/overview.md: each case runs on a fixture, and the code it
// exits with must be a filled cell of its command's column; each filled
// cell needs a case that reaches it.
func TestExitCodesMatchTheDocs(t *testing.T) {
	if _, err := checks.FindBash(); err != nil {
		t.Skipf("check-script needs bash 4: %v", err)
	}
	tbl := parseExitCodeTable(t, readCLIOverview(t))
	for _, want := range []int{0, 1, 2, 3} {
		if !slices.Contains(tbl.codes, want) {
			t.Errorf("Exit codes table has no row for %d", want)
		}
	}
	t.Setenv(tracker.OwnSlugEnv, "")
	cases := exitCodeCases()
	for _, command := range tbl.commands {
		if _, ok := cases[command]; !ok {
			t.Errorf("the Exit codes table has a %s column, and the test no cases for it", command)
		}
	}
	for command, list := range cases {
		reached := map[int]bool{}
		for _, c := range list {
			t.Run(command+"/"+strconv.Itoa(c.code)+" "+c.name, func(t *testing.T) {
				err := c.run(t)
				got := exitOf(err)
				if msg := tbl.undocumentedExit(command, got); msg != "" {
					t.Errorf("%s (err: %v)", msg, err)
				}
				if got != c.code {
					t.Errorf("%s %s: exit %d, want %d (err: %v)", command, c.name, got, c.code, err)
					return
				}
				reached[got] = true
			})
		}
		for _, code := range tbl.codesOf(command) {
			if !reached[code] {
				t.Errorf("%s: docs/CLI/overview.md#exit-codes documents exit %d (%q), and no case reaches it", command, code, tbl.documented[command][code])
			}
		}
	}
}

// An exit code a command's column leaves out is named, as is a command the
// table has no column for: the check TestExitCodesMatchTheDocs makes.
func TestExitCodesTableNamesAnUndocumentedCode(t *testing.T) {
	doc := "intro\n\n### Exit codes\n\n| Code | `dispatch` |\n|:--|:--|\n| 0 | started |\n| 1 | failed |\n| 3 | — |\n\n### next\n"
	tbl := parseExitCodeTable(t, doc)
	if msg := tbl.undocumentedExit("dispatch", 0); msg != "" {
		t.Errorf("a documented code is named: %s", msg)
	}
	if msg := tbl.undocumentedExit("dispatch", 3); !strings.Contains(msg, "dispatch exited 3, which its column") {
		t.Errorf("a — cell: %q", msg)
	}
	if msg := tbl.undocumentedExit("dispatch", 2); !strings.Contains(msg, "dispatch exited 2") {
		t.Errorf("a code with no row: %q", msg)
	}
	if msg := tbl.undocumentedExit("ship", 0); !strings.Contains(msg, "ship has no column") {
		t.Errorf("a command with no column: %q", msg)
	}
}
