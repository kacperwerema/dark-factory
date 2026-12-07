package tracker

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewestHandoffNote(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"2026-10-01-lead-session.md", "2026-10-13-lead-session.md",
		"2026-10-02-lead-p.md", "2026-10-09-lead-p.md",
		"2026-10-20-lead-other.md", "notes.md",
	} {
		os.WriteFile(filepath.Join(dir, name), []byte("x"), 0644)
	}
	if got := NewestHandoffNote(dir, "lead-p"); got != filepath.Join(dir, "2026-10-09-lead-p.md") {
		t.Errorf("own note should win over legacy: %q", got)
	}
	os.Remove(filepath.Join(dir, "2026-10-02-lead-p.md"))
	os.Remove(filepath.Join(dir, "2026-10-09-lead-p.md"))
	if got := NewestHandoffNote(dir, "lead-p"); got != filepath.Join(dir, "2026-10-13-lead-session.md") {
		t.Errorf("falls back to the newest legacy note: %q", got)
	}
	if got := NewestHandoffNote(filepath.Join(dir, "missing"), "lead-p"); got != "" {
		t.Errorf("missing dir: %q", got)
	}
}

func TestLeadsSurviveCloneAndSchema(t *testing.T) {
	wf := &WorkflowConfig{Leads: LeadsConfig{Project: "P", ProjectAddendum: "A", Epic: "E", GreenBranchMinutes: 45, IdleMinutes: 90, RotateContextTokens: 200_000, Tools: []string{"Artifact"}, Setup: "lean"}}
	c := wf.Clone()
	if got := c.Leads; !reflect.DeepEqual(got, wf.Leads) {
		t.Fatalf("Clone dropped leads: %+v", got)
	}
	c.Leads.Tools[0] = "changed"
	if wf.Leads.Tools[0] != "Artifact" {
		t.Fatal("Clone shares leads.tools with the original")
	}
	var found bool
	for _, sec := range WorkflowSchemaSections() {
		if sec.Path == "leads" && len(sec.Fields) == 8 {
			found = true
		}
	}
	if !found {
		t.Fatal("help schema has no leads section with project_addendum/green_branch_minutes/idle_minutes/rotate_context_tokens/tools/setup/project/epic")
	}
}

// TestLeadSessionDocNamesLeadRulesAndScopeBoxes keeps the lead-session doc in
// step with the brief's rules-in-the-body lines.
func TestLeadSessionDocNamesLeadRulesAndScopeBoxes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "patterns", "lead-session.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{
		`append <slug> --section "Lead rules"`,
		"A scope change mid-issue is a box, not a message",
		"owner boxes and other issues' boxes are untouched; your own Implementation/Testing/Shipping boxes are yours",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/patterns/lead-session.md lacks %q", want)
		}
	}
}

// The flush starts from the newest note a flush wrote: a rotate note's Next
// is the state file's Tomorrow notes, which can be days old
// (product/lead-flush-2026-12-05's retro). It names the rotate notes since.
func TestPreviousFlushNoteSkipsRotateNotes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string, at time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	base := time.Date(2026, 12, 4, 23, 0, 0, 0, time.Local)
	if note, rotated := PreviousFlushNote(dir, "lead-p"); note != "" || len(rotated) != 0 {
		t.Fatalf("no notes: %q %v", note, rotated)
	}
	rot1 := write("2026-12-04-lead-p.md", "\n# Handoff: lead-p, 2026-12-04 09:55 (rotate)\n\n## Next\n\n1. stale item\n", base.Add(-10*time.Hour))
	note, rotated := PreviousFlushNote(dir, "lead-p")
	if note != "" || len(rotated) != 1 || rotated[0] != rot1 {
		t.Fatalf("only a rotate note: %q %v, want none and [%s]", note, rotated, rot1)
	}
	flush := write("2026-12-04-lead-p.2300.md", "# Handoff: lead-p, 2026-12-04 (daily flush)\n\n## Next\n\n1. real item\n", base)
	rot2 := write("2026-12-05-lead-p.md", "# Handoff: lead-p, 2026-12-05 09:55 (rotate)\n", base.Add(11*time.Hour))
	note, rotated = PreviousFlushNote(dir, "lead-p")
	if note != flush || len(rotated) != 1 || rotated[0] != rot2 {
		t.Errorf("got %q %v, want %s and [%s]", note, rotated, flush, rot2)
	}
	if NewestHandoffNote(dir, "lead-p") != rot2 {
		t.Errorf("NewestHandoffNote changed: %q, want the rotate note %s (the spawn brief still carries the newest)", NewestHandoffNote(dir, "lead-p"), rot2)
	}
	if IsRotateNote(flush) || !IsRotateNote(rot1) || IsRotateNote(filepath.Join(dir, "missing.md")) {
		t.Error("IsRotateNote reads the title's (rotate)")
	}
}
