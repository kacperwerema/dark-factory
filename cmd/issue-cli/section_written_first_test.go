package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// TestABundledPromptsSectionIsGatedBeforeItsMoveAppendsIt: when a status's
// prompt tells the worker to write under ## X, and a move out of that status
// appends ## X (its boxes), the move must first check that ## X was written
// (has_section or section_min_length on X). Without that check the move
// passes with no X and the append writes a ## X holding only the boxes: the
// prompt said "write it first", but the section only appears after the move
// (cli/guidance-says-write-the-brief-first-but-the-brief-section-only-appears;
// content and marketing fixed it with brief-gate, video and legal had it).
func TestABundledPromptsSectionIsGatedBeforeItsMoveAppendsIt(t *testing.T) {
	for _, name := range workflowupgrade.Templates() {
		data, err := workflowupgrade.ReadTemplate(name)
		if err != nil {
			t.Fatalf("read template %q: %v", name, err)
		}
		tmp := filepath.Join(t.TempDir(), name+".yaml")
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			t.Fatal(err)
		}
		base, err := tracker.LoadWorkflow(tmp)
		if err != nil {
			t.Fatalf("LoadWorkflow(%s): %v", name, err)
		}
		views := map[string]*tracker.WorkflowConfig{"(base)": base}
		for typ := range base.Types {
			views[typ] = base.ForType(typ)
		}
		for view, cfg := range views {
			for _, tr := range cfg.Transitions {
				st := cfg.GetStatus(tr.From)
				if st == nil {
					continue
				}
				gated := map[string]bool{}
				for _, a := range tr.Actions {
					if a.Type == "validate" && a.Section != "" &&
						(strings.HasPrefix(a.Rule, "has_section") || strings.HasPrefix(a.Rule, "section_min_length")) {
						gated[a.Section] = true
					}
					if a.Type != "append_section" || a.Title == "" {
						continue
					}
					if !strings.Contains(st.Prompt, "under ## "+a.Title) {
						continue
					}
					if !gated[a.Title] {
						t.Errorf("%s %s: %s → %s appends ## %s, which the %q prompt says to write first, without checking it was written: add a section_min_length validate on %q before the append_section",
							name, view, tr.From, tr.To, a.Title, tr.From, a.Title)
					}
				}
			}
		}
	}
}
