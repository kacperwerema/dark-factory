package tracker

import (
	"strings"
	"testing"
)

// all_checkboxes_checked waits for every box; "except owner" leaves out the
// owner's; another argument is refused by the rule and by lint.
func TestAllCheckboxesArgument(t *testing.T) {
	wf := &WorkflowConfig{}
	const owners = "## Acceptance Criteria\n- [x] Works\n- [ ] Looks right (owner)\n\n## Human Testing\n- [ ] Seen\n"
	issue := func(body string) *Issue { return &Issue{Slug: "x", BodyRaw: body} }

	if err := wf.checkRule("all_checkboxes_checked", issue(owners), nil); err == nil || !strings.Contains(err.Error(), "AC2") {
		t.Errorf("no argument, owner boxes open: err = %v", err)
	}
	for _, rule := range []string{"all_checkboxes_checked: except owner", "all_checkboxes_checked:except owner"} {
		if err := wf.checkRule(rule, issue(owners), nil); err != nil {
			t.Errorf("%s, only owner boxes open: %v", rule, err)
		}
		if err := wf.checkRule(rule, issue(owners+"\n## Plan\n- [ ] Step\n"), nil); err == nil || !strings.Contains(err.Error(), "Step") {
			t.Errorf("%s, a plain box open: err = %v", rule, err)
		}
		if err := wf.checkRule(rule, issue("```\n- [ ] fenced\n```\n<!-- removed AC2: gone -->\n"), nil); err != nil {
			t.Errorf("%s, no box: %v", rule, err)
		}
	}

	const bad = "all_checkboxes_checked: except owners"
	if err := wf.checkRule(bad, issue("- [x] done\n"), nil); err == nil || !strings.Contains(err.Error(), `"except owner"`) {
		t.Errorf("%s: err = %v", bad, err)
	}
	edge := func(rule string) *WorkflowConfig {
		return &WorkflowConfig{Transitions: []WorkflowTransition{{From: "a", To: "b", Actions: []WorkflowAction{{Type: "validate", Rule: rule}}}}}
	}
	if got := edge(bad).lintRules(); len(got) != 1 {
		t.Errorf("lint on %s: %q", bad, got)
	}
	if got := edge("all_checkboxes_checked: except owner").lintRules(); len(got) != 0 {
		t.Errorf("lint on the good argument: %q", got)
	}
}
