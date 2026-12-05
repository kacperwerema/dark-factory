package outputs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A --path output takes new versions: its first revise copies the path's
// file onto the shelf as v1 and the new version as v2; from then on it is a
// shelf file. 2026-11-26: a project lead asked for output revise on a --path
// output, and both --file and --append-section refused it.
func TestRevisePathOutput(t *testing.T) {
	const v1Text = "# Plan\n\nv1\n"
	const v2Text = v1Text + "\n## Follow-ups\n\n- one\n"
	for _, how := range []string{"--file", "--append-section"} {
		t.Run(how, func(t *testing.T) {
			p := project(t)
			writeFile(t, filepath.Join(p.Root(), "docs", "plan.md"), v1Text)
			o, err := Add(p, AddInput{Department: "marketing", Title: "Plan", Kind: "report", Path: "docs/plan.md", By: "agent-a"}, now)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Review(p, o.ID, StateApproved, "ok", "on the shelf", "owner", now); err != nil {
				t.Fatal(err)
			}
			var v2 *Output
			if how == "--file" {
				src := filepath.Join(t.TempDir(), "plan.md")
				writeFile(t, src, v2Text)
				v2, err = Revise(p, o.ID, src, "adds follow-ups", "agent-b", now.Add(time.Hour))
			} else {
				v2, err = AppendSection(p, o.ID, "Follow-ups", "- one\n", "adds follow-ups", "agent-b", now.Add(time.Hour))
			}
			if err != nil {
				t.Fatal(err)
			}
			if v2.Version() != 2 || len(v2.Versions) != 2 || v2.State != StateReview || v2.Path != "docs/plan.md" {
				t.Fatalf("v2 = %+v", v2)
			}
			v1 := v2.Previous()
			if v1.N != 1 || v1.File == "" || v1.By != "agent-a" || !v1.Date.Equal(o.Added) {
				t.Errorf("v1 = %+v", v1)
			}
			if got, _ := os.ReadFile(filepath.Join(FilesDir(p), v1.File)); string(got) != v1Text {
				t.Errorf("v1 copy = %q", got)
			}
			if got, _ := os.ReadFile(LocalPath(p, v2)); string(got) != v2Text {
				t.Errorf("v2 = %q", got)
			}
			if v2.Versions[1].Note != "adds follow-ups" || v2.Versions[1].By != "agent-b" || !strings.Contains(v2.File, "-v2-") {
				t.Errorf("v2 version = %+v, file %q", v2.Versions[1], v2.File)
			}
			if got, _ := os.ReadFile(filepath.Join(p.Root(), "docs", "plan.md")); string(got) != v1Text {
				t.Errorf("the repo file changed: %q", got)
			}
			// A third version builds on the second, as for any shelf file.
			v3, err := AppendSection(p, o.ID, "More", "- two\n", "", "agent-b", now.Add(2*time.Hour))
			if err != nil || v3.Version() != 3 || v3.Previous().File != v2.File {
				t.Fatalf("v3 = %+v, %v", v3, err)
			}
		})
	}
}

// output add's same-title hint names a --path output too: revise takes it.
func TestSameTitleNamesPathOutput(t *testing.T) {
	p := project(t)
	writeFile(t, filepath.Join(p.Root(), "docs", "plan.md"), "# Plan\n")
	o, err := Add(p, AddInput{Department: "marketing", Title: "Plan", Kind: "report", Path: "docs/plan.md", Issue: "seo/plan"}, now)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := Load(p)
	if same := SameTitle(list, "seo/plan", "plan"); same == nil || same.ID != o.ID {
		t.Errorf("SameTitle = %v, want %s", same, o.ID)
	}
}

// A --path output whose file is gone takes no version: there is no v1 to
// keep, and the refusal names the path.
func TestRevisePathOutputFileGone(t *testing.T) {
	p := project(t)
	at := filepath.Join(p.Root(), "docs", "plan.md")
	writeFile(t, at, "# Plan\n")
	o, err := Add(p, AddInput{Department: "marketing", Title: "Plan", Kind: "report", Path: "docs/plan.md"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "plan.md")
	writeFile(t, src, "# Plan 2\n")
	if _, err := Revise(p, o.ID, src, "", "agent", now); err == nil || !strings.Contains(err.Error(), "docs/plan.md") {
		t.Errorf("revise with the path's file gone = %v", err)
	}
	list, _ := Load(p)
	if o, _ := Find(list, o.ID); o.Version() != 1 || o.File != "" {
		t.Errorf("after the refusal = %+v", o)
	}
}
