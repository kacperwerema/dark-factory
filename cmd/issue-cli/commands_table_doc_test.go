package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// commandsTableRowRE finds each `issue-cli <word>` a row's first cell names;
// a row may name several (`issue-cli ask …` / `issue-cli answer …`).
var commandsTableRowRE = regexp.MustCompile("`issue-cli ([a-z][a-z0-9-]*)")

// cliOverviewPath is the page the Commands table lives on.
var cliOverviewPath = filepath.Join("..", "..", "docs", "CLI", "overview.md")

// commandsTableRawNames returns the `issue-cli <word>` names the rows of the
// page's "## Commands" table write, as written (aliases left as they are).
func commandsTableRawNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	doc, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	start := strings.Index(text, "\n## Commands\n")
	if start < 0 {
		t.Fatalf(`%s has no "## Commands" section`, path)
	}
	section := text[start+1:]
	if end := strings.Index(section, "\n### "); end >= 0 {
		section = section[:end]
	}
	named := map[string]bool{}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.SplitN(line, " | ", 2)
		for _, m := range commandsTableRowRE.FindAllStringSubmatch(cells[0], -1) {
			named[m[1]] = true
		}
	}
	return named
}

// commandsTableNames reads docs/CLI/overview.md's "## Commands" table and
// returns the commands its rows name, aliases resolved to their command.
func commandsTableNames(t *testing.T) map[string]bool {
	t.Helper()
	named := map[string]bool{}
	for name := range commandsTableRawNames(t, cliOverviewPath) {
		if canonical, ok := commandAliases[name]; ok {
			name = canonical
		}
		named[name] = true
	}
	return named
}

// uncoveredCommands lists the names no row writes as `issue-cli <name>`. A row
// for an alias alone does not count: `issue-cli --help` lists the command by
// its own name, and a reader looks that name up on the page.
func uncoveredCommands(names []string, rows map[string]bool) []string {
	var missing []string
	for _, name := range names {
		if !rows[name] {
			missing = append(missing, name)
		}
	}
	return missing
}

// Every command `issue-cli --help` lists has a row in docs/CLI/overview.md's
// Commands table under its own name. The names come from the command table
// (commandRegistry), not from parsing --help's text, which also prints the
// configured projects.
func TestCLIOverviewCoversEveryCommand(t *testing.T) {
	rows := commandsTableRawNames(t, cliOverviewPath)
	for _, name := range uncoveredCommands(commandNames(), rows) {
		t.Errorf("docs/CLI/overview.md's Commands table has no `issue-cli %s` row (an alias's row does not count); add one worded from its --help short line (%q)", name, commandRegistry[name].ShortHelp)
	}
}

// The guard goes red on a command the table gains without a docs row: a
// scratch copy of the page, read back, misses the new name and nothing else.
func TestCLIOverviewCoverageCatchesANewCommand(t *testing.T) {
	doc, err := os.ReadFile(cliOverviewPath)
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(t.TempDir(), "overview.md")
	if err := os.WriteFile(scratch, doc, 0o644); err != nil {
		t.Fatal(err)
	}
	rows := commandsTableRawNames(t, scratch)
	names := append(commandNames(), "frobnicate-zz")
	if got := uncoveredCommands(names, rows); len(got) != 1 || got[0] != "frobnicate-zz" {
		t.Errorf("a command with no row: uncovered = %q, want [frobnicate-zz]", got)
	}

	// The row that names it turns the scratch page green again.
	withRow := strings.Replace(string(doc), "| `issue-cli next`", "| `issue-cli frobnicate-zz` | Frob |\n| `issue-cli next`", 1)
	if err := os.WriteFile(scratch, []byte(withRow), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := uncoveredCommands(names, commandsTableRawNames(t, scratch)); len(got) != 0 {
		t.Errorf("after adding its row: uncovered = %q, want none", got)
	}
}

// Every row of docs/CLI/overview.md's Commands table names a command that
// exists, so the table stays the one list a reader scans for what issue-cli
// can do. A command with no row fails TestEveryCommandJoinsEveryRegistry
// (command_checklist_test.go), with every other list it is missing from.
func TestCommandsTableNamesOnlyCommands(t *testing.T) {
	named := commandsTableNames(t)
	for name := range named {
		if commandRegistry[name] == nil {
			t.Errorf("docs/CLI/overview.md's Commands table names `issue-cli %s`, which is not a command or alias", name)
		}
	}
}
