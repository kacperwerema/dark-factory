package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goWithExec is a Go file whose funcs each run the given calls, e.g.
// {"run": {"exec.Command", "exec.CommandContext"}}.
func goWithExec(funcs map[string][]string) string {
	var b strings.Builder
	b.WriteString("package a\n\nimport (\n\t\"context\"\n\t\"os/exec\"\n)\n\nvar _ = context.Background\n")
	for name, calls := range funcs {
		b.WriteString("\nfunc " + name + "() {\n")
		for _, c := range calls {
			if c == "exec.CommandContext" {
				b.WriteString("\texec.CommandContext(context.Background(), \"git\").Run()\n")
			} else {
				b.WriteString("\texec.Command(\"git\").Run()\n")
			}
		}
		b.WriteString("}\n")
	}
	return b.String()
}

// A branch commit that adds a bare exec.Command to a production function
// under cmd/ or internal/ is told the exec.CommandContext rule, its guard
// test and the execNoDeadline fix; a CommandContext, a function already
// listed, a count that didn't grow, a test file and cmd/playtest get none.
func TestCommitMsgNamesTheExecDeadlineRule(t *testing.T) {
	dir, git := guardRepo(t, true)
	writeRepoFile(t, dir, "internal/a/old.go", goWithExec(map[string][]string{"kept": {"exec.Command"}}))
	writeRepoFile(t, dir, execDeadlineList, "package procs\n\nvar execNoDeadline = map[string]string{\n\t\"internal/a/old.go kept\": \"why\",\n\t\"internal/a/a.go listed\": \"why\",\n}\n")
	git("add", ".")
	git("commit", "-q", "-m", "init a")
	git("checkout", "-q", "-b", "work/x")

	writeRepoFile(t, dir, "internal/a/a.go", goWithExec(map[string][]string{
		"run":     {"exec.Command", "exec.Command"},
		"bounded": {"exec.CommandContext"},
		"listed":  {"exec.Command"},
	}))
	writeRepoFile(t, dir, "internal/a/old.go", goWithExec(map[string][]string{"kept": {"exec.Command"}, "grown": {"exec.Command"}}))
	writeRepoFile(t, dir, "internal/a/a_test.go", goWithExec(map[string][]string{"inTest": {"exec.Command"}}))
	writeRepoFile(t, dir, "cmd/playtest/p.go", goWithExec(map[string][]string{"tool": {"exec.Command"}}))
	git("add", ".")

	got := strings.Join(guardLimitNotes(dir), "\n")
	for _, want := range []string{
		`internal/a/a.go run adds exec.Command with no deadline: make guard-check fails it (TestEveryExecCommandHasADeadlineOrIsListed). Use exec.CommandContext with a stated limit`,
		`or list "internal/a/a.go run" in execNoDeadline (internal/procs/exec_deadline_test.go) with why it may wait`,
		"internal/a/old.go grown adds exec.Command",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("notes lack %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"bounded", "a.go listed", "old.go kept", "inTest", "playtest"} {
		if strings.Contains(got, not) {
			t.Errorf("notes name %q:\n%s", not, got)
		}
	}

	// A function listed in the same commit gets no note.
	writeRepoFile(t, dir, execDeadlineList, "package procs\n\nvar execNoDeadline = map[string]string{\n\t\"internal/a/old.go kept\": \"why\",\n\t\"internal/a/old.go grown\": \"why\",\n\t\"internal/a/a.go listed\": \"why\",\n\t\"internal/a/a.go run\": \"why\",\n}\n")
	git("add", ".")
	if got := strings.Join(guardLimitNotes(dir), "\n"); strings.Contains(got, "exec.Command") {
		t.Errorf("listed functions still got notes:\n%s", got)
	}
}

// The note reads the guard's own scope and counting: the dirs it skips
// under cmd/, the list's name and file, and the call it counts.
func TestExecDeadlineNoteMatchesTheGuard(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(execDeadlineList)))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	wants := []string{"var execNoDeadline = map[string]string{", `id.Name == "exec" && sel.Sel.Name == "Command"`, `strings.HasSuffix(path, "_test.go")`}
	for _, d := range execDeadlineFreeDirs {
		wants = append(wants, `"`+d+`":`)
	}
	for _, want := range wants {
		if !strings.Contains(src, want) {
			t.Errorf("%s no longer holds %q: update cmd_commit_msg_exec_deadline.go to match", execDeadlineList, want)
		}
	}
	// Every dir the guard skips under cmd/ is one the note skips.
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"cmd/`) || !strings.Contains(line, `/":`) {
			continue
		}
		dir, _, _ := strings.Cut(strings.TrimPrefix(line, `"`), `"`)
		found := false
		for _, d := range execDeadlineFreeDirs {
			found = found || d == dir
		}
		if !found {
			t.Errorf("the guard skips %s, the note doesn't: add it to execDeadlineFreeDirs", dir)
		}
	}
}

// The move into shipping names the changelog line ship would refuse the
// branch without; with the line committed it says nothing.
func TestMoveIntoShippingNamesTheChangelogLine(t *testing.T) {
	proj, _, _, tree := shipChangelogFixture(t)
	ctx, _, _ := newTestContext(proj, false)
	issue, _, err := findIssueOrErr(ctx, "cli/sample")
	if err != nil {
		t.Fatal(err)
	}
	got := shipChangelogMoveNote(ctx, issue)
	for _, want := range []string{"no line under ## Unreleased in CHANGELOG.md yet", "issue-cli ship refuses it", `docs(changelog): <what changed>" -- CHANGELOG.md`, "--no-changelog"} {
		if !strings.Contains(got, want) {
			t.Errorf("note %q lacks %q", got, want)
		}
	}
	cl := filepath.Join(tree, "CHANGELOG.md")
	text := strings.Replace(string(mustRead(t, cl)), "## Unreleased\n\n", "## Unreleased\n\n- the feature\n", 1)
	os.WriteFile(cl, []byte(text), 0o644)
	git(t, tree, "commit", "-q", "-am", "docs(changelog): the feature")
	if got := shipChangelogMoveNote(ctx, issue); got != "" {
		t.Errorf("a branch with the line got %q", got)
	}
}
