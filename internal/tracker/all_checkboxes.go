package tracker

import (
	"fmt"
	"strings"
)

// allCheckboxesRule waits for every box of the body; with exceptOwnerArg it
// leaves out the owner's (the epic type's in progress → done: the epic's own
// criteria are done, the owner's boxes wait in the after-the-fact queue).
const (
	allCheckboxesRule = "all_checkboxes_checked"
	exceptOwnerArg    = "except owner"
)

// IsAllCheckboxesRule reports whether rule is all_checkboxes_checked, with or
// without its argument.
func IsAllCheckboxesRule(rule string) bool {
	name, _ := SplitRule(rule)
	return name == allCheckboxesRule
}

// checkAllCheckboxesArg is the error for an argument all_checkboxes_checked
// doesn't take.
func checkAllCheckboxesArg(arg string) error {
	if arg == "" || arg == exceptOwnerArg {
		return nil
	}
	return fmt.Errorf("%s takes no argument or %q, not %q", allCheckboxesRule, exceptOwnerArg, arg)
}

// RuleOpenBoxes is the open boxes of body a checkbox gate (rule) waits on:
// section_checkboxes_checked's section, all_checkboxes_checked's whole body,
// without the owner's (IsOwnerBox) for "except owner". nil for another rule.
func RuleOpenBoxes(rule, body string) []CheckboxItem {
	name, arg := SplitRule(rule)
	var open []CheckboxItem
	for _, it := range openCheckboxes(ListCheckboxes(body)) {
		switch {
		case name == "section_checkboxes_checked" && strings.EqualFold(it.Section, arg),
			name == allCheckboxesRule && (arg != exceptOwnerArg || !IsOwnerBox(it)):
			open = append(open, it)
		}
	}
	return open
}

// openBoxesExceptOwnerError is openCheckboxesError for "except owner": each
// open box that isn't the owner's, and what to do with one that is done, one
// a decision changed, and one that doesn't apply.
func openBoxesExceptOwnerError(slug string, open []CheckboxItem) *ruleFailure {
	var b strings.Builder
	what := "open boxes aren't"
	if len(open) == 1 {
		what = "open box isn't"
	}
	fmt.Fprintf(&b, "%d %s the owner's:\n", len(open), what)
	var ids []string
	for _, it := range open {
		ref := it.ID
		if ref == "" {
			ref = fmt.Sprintf("#%d", it.Index)
		} else {
			ids = append(ids, it.ID)
		}
		fmt.Fprintf(&b, "  %-4s %s\n", ref, it.Label())
	}
	if len(ids) == 0 {
		return &ruleFailure{problem: b.String(), fix: fmt.Sprintf("\nSee every box with:\n  issue-cli checklist %s", slug)}
	}
	fix := fmt.Sprintf("\nTick the ones that are done (ids, several at once):\n  issue-cli check %s %s\n"+
		"A decision changed what one says: issue-cli check-edit %s <id> --text \"...\"\n"+
		"One that doesn't apply: issue-cli check %s <id> --na \"<reason>\"\n"+
		"One that isn't met: file a child for it, and close after it", slug, strings.Join(ids, " "), slug, slug)
	return &ruleFailure{problem: b.String(), fix: fix}
}
