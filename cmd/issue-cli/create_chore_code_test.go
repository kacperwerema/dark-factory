package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const choreWorkflow = `
statuses:
  - name: idea
  - name: in progress
  - name: done
default_type: tweak
types:
  tweak:
    description: "Already decided"
  chore:
    description: "No code, no commit"
`

// TestCreateWarnsOnChoreNamingCode: a chore whose body names a Go file is
// created, with a warning on stdout that names the file and set-type; one
// naming docs or no file, and another type naming the same file, are quiet.
func TestCreateWarnsOnChoreNamingCode(t *testing.T) {
	const code = "Fold the two helpers in `cmd/issue-cli/cmd_create.go:316` into one."
	for _, c := range []struct {
		name, typ, body string
		warns           bool
	}{
		{"go file", "chore", code, true},
		{"docs", "chore", "Reword docs/CLI/overview.md and cmd/issue-cli/CHANGELOG.md.", false},
		{"no file", "chore", "Write the handoff note and close the lead.", false},
		{"no body", "chore", "", false},
		{"tweak", "tweak", code, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			proj := typedProject(t, choreWorkflow, nil)
			ctx, out, errOut := testContext(proj)
			if err := runCreate(ctx, []string{"--title", "Nightly job", "--type", c.typ, "--body", c.body}); err != nil {
				t.Fatal(err)
			}
			if got := readIssueFile(t, filepath.Join(proj.IssueDir, "nightly-job.md")); !strings.Contains(got, `type: "`+c.typ+`"`) {
				t.Errorf("not created as a %s:\n%s", c.typ, got)
			}
			if errOut.Len() != 0 {
				t.Errorf("stderr is not empty:\n%s", errOut)
			}
			if !c.warns {
				if strings.Contains(out.String(), "commits no code") {
					t.Errorf("warned:\n%s", out)
				}
				return
			}
			for _, want := range []string{"⚠ A chore commits no code", "names cmd/issue-cli/cmd_create.go.", "issue-cli set-type nightly-job <type>"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("stdout lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestChoreCodeFiles(t *testing.T) {
	for _, c := range []struct {
		body string
		want []string
	}{
		{"internal/lint/lint.go and ./scripts/under-load.sh, (playtest/sessions/a.yaml) internal/lint/lint.go",
			[]string{"internal/lint/lint.go", "scripts/under-load.sh", "playtest/sessions/a.yaml"}},
		{"every cmd/issue-cli/*.go file", []string{"cmd/issue-cli/*.go"}},
		{"See cmd/issue-cli/cmd_create.go.", []string{"cmd/issue-cli/cmd_create.go"}},
		{"internal/viewer, internal/tracker.Issue, cmd/issue-cli.", nil},
		{"docs/internal/x.go https://example.com/cmd/x.go /tmp/scripts/x.sh mycmd/x.go", nil},
		{"playtest/README.md main.go", nil},
	} {
		if got := choreCodeFiles("chore", c.body); !slices.Equal(got, c.want) {
			t.Errorf("choreCodeFiles(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}

func TestWarnChoreCodeCapsTheList(t *testing.T) {
	var b bytes.Buffer
	warnChoreCode(&b, "x/new", []string{"cmd/a.go", "cmd/b.go", "cmd/c.go", "cmd/d.go", "cmd/e.go"})
	if got := b.String(); !strings.Contains(got, "names cmd/a.go, cmd/b.go, cmd/c.go and 2 more.") {
		t.Errorf("list not capped at %d:\n%s", choreCodeShown, got)
	}
}
