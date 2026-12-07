package workflowupgrade

import (
	"strings"
	"testing"
)

// StampProblems names an entry newer than the stamp and a stamp no entry
// for the template has; entries for other templates don't count.
func TestStampProblems(t *testing.T) {
	entries := []Entry{
		{ID: "a", Version: "v0.2.0", Templates: []string{"development"}},
		{ID: "b", Version: "v0.9.0", Templates: []string{"review"}},
	}
	if p := StampProblems(entries, "development", "v0.2.0"); len(p) != 0 {
		t.Errorf("a stamp an entry has: %q", p)
	}
	p := StampProblems(entries, "development", "v0.3.0")
	if len(p) != 1 || !strings.Contains(p[0], "development@v0.3.0 has no catalog entry with that version") {
		t.Errorf("a stamp no entry has: %q", p)
	}
	p = StampProblems(entries, "development", "v0.1.0")
	if len(p) != 2 || !strings.Contains(p[0], "a: entry version v0.2.0 is newer than the template stamp v0.1.0") {
		t.Errorf("an entry past the stamp: %q", p)
	}
}
