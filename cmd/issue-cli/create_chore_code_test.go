package main

import (
	"bytes"
	"os"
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
				if strings.Contains(out.String(), "commits nothing") {
					t.Errorf("warned:\n%s", out)
				}
				return
			}
			for _, want := range []string{"⚠ A chore commits nothing", "names cmd/issue-cli/cmd_create.go.", "issue-cli set-type nightly-job <type>"} {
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
		if got := choreCodeFiles("", "chore", c.body); !slices.Equal(got, c.want) {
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

// TestCreateWarnsOnChoreNamingARepoFile: a website's chore that edits its
// workflow.yaml and a department's role.md (fundacja-oko, sweep
// o-20261206-3c45 cause 1) needs a commit and a ship as much as code does:
// create warns for any file the project's folder has. A file it doesn't
// have, one inside the issues folder or a dot folder, and an absolute path
// or URL stay quiet.
func TestCreateWarnsOnChoreNamingARepoFile(t *testing.T) {
	proj := typedProject(t, choreWorkflow, nil)
	root := filepath.Dir(proj.IssueDir)
	for _, f := range []string{"departments/marketing/role.md", ".git/config", "issues/notes.md"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, f), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"workflow and role", "Reword the S2 box in workflow.yaml and `departments/marketing/role.md`; ./workflow.yaml again.",
			[]string{"workflow.yaml", "departments/marketing/role.md"}},
		{"missing file", "Write README.md and docs/new-page.md.", nil},
		{"issues and dot folders", "Read issues/notes.md and .git/config.", nil},
		{"absolute and url", root + "/workflow.yaml https://example.com/workflow.yaml", nil},
		{"code before repo file", "cmd/x/y.go then workflow.yaml", []string{"cmd/x/y.go", "workflow.yaml"}},
	} {
		if got := choreCodeFiles(root, "chore", c.body); !slices.Equal(got, c.want) {
			t.Errorf("%s: choreCodeFiles(%q) = %q, want %q", c.name, c.body, got, c.want)
		}
	}
	ctx, out, _ := testContext(proj)
	if err := runCreate(ctx, []string{"--title", "S2 box", "--type", "chore", "--body", "Reword the S2 box in workflow.yaml."}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"⚠ A chore commits nothing, but this one's body names workflow.yaml.", "issue-cli set-type s2-box <type>"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
}

// TestBundledChoreSaysToRetypeAtIdea: the development template's chore
// tells its worker at idea, while set-type still works, to retype a brief
// that changes a tracked file; at in progress, where set-type is refused, a
// late find is left undone and named in a question: comment, never committed
// (fundacja-oko, sweep o-20261206-3c45 cause 1).
func TestBundledChoreSaysToRetypeAtIdea(t *testing.T) {
	tmpl, err := os.ReadFile("templates/workflow/development.yaml")
	if err != nil {
		t.Fatal(err)
	}
	wf := typedProject(t, string(tmpl), nil).LoadWorkflow().ForType("chore")
	idea := wf.StatusPrompt("idea")
	for _, want := range []string{"tracks", "issue-cli set-type <slug> docs", "commit and ship included", `--to "in progress"`} {
		if !strings.Contains(idea, want) {
			t.Errorf("chore's idea prompt lacks %q:\n%s", want, idea)
		}
	}
	work := wf.StatusPrompt("in progress")
	for _, want := range []string{"no commit to make", "change a tracked file after all", "leave that step undone", "`question:` comment"} {
		if !strings.Contains(work, want) {
			t.Errorf("chore's in-progress prompt lacks %q:\n%s", want, work)
		}
	}
}
