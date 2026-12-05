package tracker

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"
)

// A parsed issue keeps no substring of the string ParseIssue makes of the
// file: a kept body, title or comment would pin the whole file copy, and the
// viewer held one such copy per re-parse of a changed file.
func TestParseIssueKeepsNoFileCopy(t *testing.T) {
	var file weak.Pointer[byte]
	orig := fileText
	fileText = func(data []byte) string {
		s := orig(data)
		file = weak.Make(unsafe.StringData(s))
		return s
	}
	t.Cleanup(func() { fileText = orig })

	var b strings.Builder
	b.WriteString("---\ntitle: \"Pinned file\"\nstatus: \"In Progress\"\nslug: pinned\nsystem: UI\nrepo: someone/atlas\nnumber: 7\nreviewer: \"someone\"\ntype: bugfix\n---\n\n## Why\n\n")
	b.WriteString(strings.Repeat("a body line that makes the file big\n", 600))
	b.WriteString("\n<!-- issue-viewer-comments\n")
	for i := 0; i < 50; i++ {
		b.WriteString(`{"id":1,"date":"2026-11-28T10:00:00+01:00","text":"progress: ` + strings.Repeat("x", 300) + `","status":"open","author":"agent"}` + "\n")
	}
	b.WriteString("-->\n")
	data := []byte(b.String())

	issue, err := ParseIssue("pinned.md", data)
	if err != nil {
		t.Fatal(err)
	}
	data = nil
	runtime.GC()
	runtime.GC()
	if file.Value() != nil {
		t.Errorf("the parsed issue still holds the %d-byte file copy ParseIssue made", b.Len())
	}

	// What it keeps is still all there.
	if issue.Title != "Pinned file" || issue.Status != "in progress" || issue.Slug != "pinned" || issue.Type != "bugfix" ||
		!strings.HasPrefix(issue.BodyRaw, "## Why") || len(issue.Comments()) != 50 || len(issue.ExtraFields) == 0 {
		t.Errorf("parsed issue lost a field: title %q status %q slug %q type %q comments %d extra %d body %.20q",
			issue.Title, issue.Status, issue.Slug, issue.Type, len(issue.Comments()), len(issue.ExtraFields), issue.BodyRaw)
	}
	runtime.KeepAlive(issue)
}

// Work that outlives a request keeps its copy of the project (a workflow's
// LookupIssue closure, kept in the stats aggregate until its next rebuild):
// after release that copy must not keep the request's board load, or every
// file changed since then stays in memory twice until the holder lets go.
func TestReleasedBoardLoadIsNotKept(t *testing.T) {
	dir := t.TempDir()
	writeIssueFile(t, dir, "kept.md", "---\ntitle: Kept\nstatus: idea\n---\n\n"+strings.Repeat("body\n", 2000))
	p := &Project{Slug: "atlas", IssueDir: dir}
	release := p.ShareBoardLoad()
	wf := p.LoadWorkflow() // its closures hold p, as the stats aggregate's report does
	issues, err := p.LoadIssues()
	if err != nil || len(issues) != 1 {
		t.Fatalf("load: %d issues, %v", len(issues), err)
	}
	shared := weak.Make(p.board.issues[0])
	release()
	issues = nil
	runtime.GC()
	runtime.GC()
	if shared.Value() != nil {
		t.Error("the released request's board load is still reachable from its project copy")
	}
	// The copy still reads the board, fresh.
	if wf.LookupIssue("kept") == nil {
		t.Error("LookupIssue after release found nothing")
	}
	runtime.KeepAlive(wf)
	runtime.KeepAlive(p)
}
