package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestRoadmapRemovedFeaturesNameNoLiveCommand reads goal 4 of docs/roadmap.md
// and fails when the parenthesised list of removed features names a command
// commandRegistry still registers (ask and answer once did).
func TestRoadmapRemovedFeaturesNameNoLiveCommand(t *testing.T) {
	data, err := os.ReadFile("../../docs/roadmap.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^4\. .*?removed features \(([^)]*)\)`).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatal("goal 4 no longer has a 'removed features (...)' list in docs/roadmap.md")
	}
	for _, tok := range regexp.MustCompile(`[,;/]`).Split(m[1], -1) {
		name := strings.Trim(strings.TrimSpace(tok), "`")
		if _, live := commandRegistry[name]; live {
			t.Errorf("docs/roadmap.md goal 4 lists %q as removed, but commandRegistry registers it", name)
		}
	}
}
