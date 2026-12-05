package lint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// commentRefsIssue is an issue file with body and the comments, written
// the way issue-cli comment writes them.
func commentRefsIssue(t *testing.T, title, status, body string, comments ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "i.md")
	if err := os.WriteFile(p, []byte("---\ntitle: \""+title+"\"\nstatus: "+status+"\ncreated: \"2026-11-04\"\n---\n\n"+body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range comments {
		if err := tracker.AddCommentBy(p, 0, c, "cli", "agent-a"); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// AC5: one finding per open issue's comment citing a missing D-n, with the
// comment's number; closed issues and refs that exist are quiet.
func TestCheckCommentRefs(t *testing.T) {
	decisions := "## Decisions\n- **D-1** · 2026-11-01 · chat: One.\n- **D-2** · 2026-11-01 · chat: Two.\n"
	comments := []string{"progress: per D-1", "progress: per D-7"}
	env := lintProject(t, minimalWorkflow, map[string]string{
		"S/a.md":    commentRefsIssue(t, "a", "in progress", decisions, comments...),
		"S/done.md": commentRefsIssue(t, "done", "done", decisions, comments...),
	})
	got := run(t, env, "comment-refs")
	if len(got) != 1 {
		t.Fatalf("findings = %+v, want one (s/a comment #2)", got)
	}
	if !has(got, "s/a comment #2", "by agent-a", "cites D-7, but ## Decisions of s/a has no D-7 (it has D-1, D-2)", "comment edit s/a 2") {
		t.Errorf("finding: %+v", got)
	}
}
