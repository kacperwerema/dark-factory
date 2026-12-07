package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The briefing lists the checkout's files the brief names, once each, in
// order, so a step that needs several reads them in one turn.
func TestBriefingListsTheFilesTheBriefNames(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"internal/spend/nudge.go", "docs/agent-dispatch.md", "cmd/x/main.go"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	body := "The hook (`internal/spend/nudge.go:45`) and docs/agent-dispatch.md#worker-setup. Again internal/spend/nudge.go. " +
		"Gone: internal/spend/gone.go, issues/Factory/x.md, https://example.com/a/b.html, a folder internal/spend. Last: cmd/x/main.go."
	if got := strings.Join(NamedFiles(dir, body), " "); got != "internal/spend/nudge.go docs/agent-dispatch.md cmd/x/main.go" {
		t.Errorf("NamedFiles: %q", got)
	}
	if NamedFilesLine(dir, "No paths here.") != "" || NamedFilesLine("", body) != "" {
		t.Error("a brief naming no file, or no checkout: want no line")
	}

	issue := &Issue{Slug: "factory/x", Title: "T", Status: "idea", BodyRaw: body}
	prompt := BuildAgentPrompt(&Project{Slug: "dark-factory", WorkDir: dir}, issue, nil, "", "")
	_, rest, _ := strings.Cut(prompt, "## Reading code and docs\n")
	section, _, _ := strings.Cut(rest, "\n## ")
	if !strings.Contains(section, "Files the brief names: internal/spend/nudge.go, docs/agent-dispatch.md, cmd/x/main.go. A step that needs several of them reads them in one turn") {
		t.Errorf("Reading code and docs lacks the brief's files:\n%s", section)
	}
	// A brief naming none leaves the section as it was.
	issue.BodyRaw = "Body."
	if prompt := BuildAgentPrompt(&Project{Slug: "dark-factory", WorkDir: dir}, issue, nil, "", ""); strings.Contains(prompt, "Files the brief names") || strings.Contains(prompt, "{{named_files}}") {
		t.Errorf("no files: the line or its placeholder shows")
	}
}
