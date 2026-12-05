package viewer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

const systemsWorkflow = `statuses:
  - name: "idea"
  - name: "in design"
  - name: "in progress"
  - name: "testing"
  - name: "done"
  - name: "obsolete"
    optional: true
transitions:
  - from: "idea"
    to: "in design"
  - from: "in design"
    to: "in progress"
    actions:
      - type: require_human_approval
        status: "in progress"
  - from: "in progress"
    to: "testing"
  - from: "testing"
    to: "done"
workbench:
  systems:
    AI:
      summary: "How teams choose plays"
      design_doc: docs/ai/play-calls.md
      families:
        Play calls:
          summary: "Calls per stage"
          umbrella: ai/play-calls
`

type systemsFixture struct {
	proj tracker.Project
	root string
}

// writeSystemIssue writes issues/<slug>.md with the given frontmatter lines.
func writeSystemIssue(t *testing.T, root, slug, title, status, system, extra, body string) {
	t.Helper()
	fp := filepath.Join(root, "issues", slug+".md")
	if err := os.MkdirAll(filepath.Dir(fp), 0755); err != nil {
		t.Fatal(err)
	}
	fm := "---\ntitle: \"" + title + "\"\nstatus: \"" + status + "\"\n"
	if system != "" {
		fm += "system: \"" + system + "\"\n"
	}
	if err := os.WriteFile(fp, []byte(fm+extra+"---\n\n"+body+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

func setupSystemsProject(t *testing.T) systemsFixture {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workflow.yaml"), []byte(systemsWorkflow), 0644); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(filepath.Join(docs, "ai"), 0755); err != nil {
		t.Fatal(err)
	}
	doc := "---\ntitle: \"Play calls\"\n---\n\n# Play calls\n\n## Rules\n\nCards per map.\n\n## Shouts and tempo\n\nAs decided in ai/shouts#D-1.\n\n## The AI caller\n\nFit vs read.\n"
	if err := os.WriteFile(filepath.Join(docs, "ai", "play-calls.md"), []byte(doc), 0644); err != nil {
		t.Fatal(err)
	}

	writeSystemIssue(t, root, "ai/play-calls", "Play calls", "in progress", "AI", "", "")
	writeSystemIssue(t, root, "ai/call-modal", "Call modal", "done", "AI", "parent: \"ai/play-calls\"\n", "")
	writeSystemIssue(t, root, "ai/caller-fit", "Caller fit", "testing", "AI", "parent: \"ai/play-calls\"\n", "")
	writeSystemIssue(t, root, "ai/shouts", "Shouts", "done", "AI", "",
		"## Decisions\n- **D-1** · 2026-10-01 · chat: Shouts set the tempo, \"ok\"\n- **D-2** · 2026-10-03 · chat: A card's **tempo** replaces the shouts, \"yes\" (replaces ai/shouts#D-1)")
	writeSystemIssue(t, root, "ai/scouting", "Scouting", "idea", "ai", "",
		"<!-- issue-viewer-comments\n{\"id\":1,\"block\":0,\"date\":\"2026-10-09\",\"text\":\"balance: dominant-plays · open\\nhypothesis: one card per book dominates\",\"status\":\"open\",\"source\":\"cli\"}\n-->")
	writeSystemIssue(t, root, "ai/old", "Old", "obsolete", "AI", "", "")
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		writeSystemIssue(t, root, "ai/idea-"+n, "Idea "+n, "idea", "AI", "", "")
	}
	writeSystemIssue(t, root, "sim/siege", "Siege", "in design", "Sim", "", "")
	writeSystemIssue(t, root, "sim/lanes", "Lanes", "idea", "Sim", "parent: \"sim/siege\"\n", "## Decisions\nWe picked option B (free-form).")
	writeSystemIssue(t, root, "ai/heroes", "Heroes", "idea", "AI", "parent: \"sim/siege\"\n", "")
	writeSystemIssue(t, root, "loose", "Loose", "idea", "", "", "")

	return systemsFixture{
		root: root,
		proj: tracker.Project{Name: "Game", Slug: "rd", IssueDir: filepath.Join(root, "issues"), DocsDir: docs, WorkflowFile: filepath.Join(root, "workflow.yaml"), WorkDir: root},
	}
}

// noBranches stubs the doc panel's git scan.
func noBranches(t *testing.T) {
	t.Helper()
	old := openDocBranches
	openDocBranches = func(string, string, []*tracker.Issue) ([]docBranch, bool) { return nil, true }
	t.Cleanup(func() { openDocBranches = old })
}

func assertContains(t *testing.T, page string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(page, w) {
			t.Errorf("page is missing %q", w)
		}
	}
}

func TestSidebar_SystemsEntryVisibility(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workflow.yaml"), []byte("statuses:\n  - name: idea\n  - name: done\n"), 0644); err != nil {
		t.Fatal(err)
	}
	writeSystemIssue(t, root, "plain", "Plain", "idea", "", "", "")
	proj := tracker.Project{Name: "Plain", Slug: "pl", IssueDir: filepath.Join(root, "issues"), WorkflowFile: filepath.Join(root, "workflow.yaml")}
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	if page := pageGet(t, ts.URL+"/p/pl/graph"); strings.Contains(page, `data-testid="nav.tab.systems"`) {
		t.Error("Systems shows for a project whose issues have no system")
	}
	writeSystemIssue(t, root, "sys", "With system", "idea", "Core", "", "")
	page := pageGet(t, ts.URL+"/p/pl/graph")
	assertContains(t, page, `data-testid="nav.tab.systems"`)
}

func TestBalance_SystemFilter(t *testing.T) {
	f := setupSystemsProject(t)
	wf := strings.Replace(systemsWorkflow, "workbench:\n", "workbench:\n  balance:\n    comment_prefix: \"balance:\"\n", 1)
	if err := os.WriteFile(f.proj.WorkflowFile, []byte(wf), 0644); err != nil {
		t.Fatal(err)
	}
	writeSystemIssue(t, f.root, "sim/creeps", "Creeps", "idea", "Sim", "",
		"<!-- issue-viewer-comments\n{\"id\":1,\"block\":0,\"date\":\"2026-10-09\",\"text\":\"balance: creep-gold · open\\nhypothesis: camps pay too much\",\"status\":\"open\",\"source\":\"cli\"}\n-->")
	noBranches(t)
	ts := newTestServer(t, []tracker.Project{f.proj})
	defer ts.Close()

	page := pageGet(t, ts.URL+"/p/rd/balance?system=ai")
	assertContains(t, page, `data-testid="balance.system"`, "dominant-plays", `href="/p/rd/balance?state=open&amp;system=ai"`)
	if strings.Contains(page, "creep-gold") {
		t.Error("?system=ai shows a Sim note")
	}
	sys := pageGet(t, ts.URL+"/p/rd/systems/AI")
	assertContains(t, sys, `href="/p/rd/balance?system=AI"`)
}

// gitRun runs git in dir and fails the test on error.
func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestDocPanel_BranchEditsSinceMergeBase(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	f := setupSystemsProject(t)
	root := f.root
	docPath := filepath.Join(root, "docs", "ai", "play-calls.md")
	gitRun(t, root, "init", "-q", "-b", "main")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "base")

	// An old branch, cut before main changed "The AI caller": behind main,
	// with no doc edits of its own, it must mark nothing.
	gitRun(t, root, "branch", "work/ai/old")
	gitRun(t, root, "checkout", "-q", "work/ai/old")
	writeFile(t, filepath.Join(root, "other.txt"), "unrelated\n")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "old work")
	gitRun(t, root, "checkout", "-q", "main")
	doc, _ := os.ReadFile(docPath)
	writeFile(t, docPath, strings.Replace(string(doc), "Fit vs read.", "Fit vs read, now with habits.", 1))
	gitRun(t, root, "commit", "-q", "-am", "main edits the caller")

	// An open branch that edits Rules, adds a section and drops The AI caller.
	gitRun(t, root, "checkout", "-q", "-b", "work/ai/caller-fit")
	doc, _ = os.ReadFile(docPath)
	edited := strings.Replace(string(doc), "Cards per map.", "Cards per map and side.", 1)
	edited = edited[:strings.Index(edited, "## The AI caller")] + "## Metrics\n\nNew.\n"
	writeFile(t, docPath, edited)
	gitRun(t, root, "commit", "-q", "-am", "caller-fit edits the doc")
	gitRun(t, root, "checkout", "-q", "main")

	issues, err := tracker.LoadIssues(f.proj.IssueDir)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	index := tracker.BuildDecisionIndex(issues, tracker.ClosedIssueFunc(&f.proj))
	p := s.docPanel(&f.proj, issues, "/p/rd", "docs/ai/play-calls.md", "/p/rd/docs/ai/play-calls", index)

	states := map[string]DocSectionView{}
	for _, sec := range p.Sections {
		states[sec.Title] = sec
	}
	want := map[string]string{
		"Rules":            sectionChanged,
		"Shouts and tempo": sectionStale,
		"The AI caller":    sectionRemoved,
		"Metrics":          sectionNew,
	}
	for title, st := range want {
		if states[title].State != st {
			t.Errorf("%s = %q, want %q (sections %+v)", title, states[title].State, st, p.Sections)
		}
	}
	if got := states["Rules"]; got.Note != "caller-fit · 1 commit" || got.NoteHref != "/p/rd/issue/ai/caller-fit" {
		t.Errorf("Rules note = %q → %q", got.Note, got.NoteHref)
	}
	if p.Branches != 1 || p.Changed != 3 || p.Stale != 1 {
		t.Errorf("counts: branches %d changed %d stale %d", p.Branches, p.Changed, p.Stale)
	}

	// A doc that exists only on a branch.
	gitRun(t, root, "checkout", "-q", "work/ai/caller-fit")
	writeFile(t, filepath.Join(root, "docs", "ai", "heroes.md"), "## Heroes\n\nOnly here.\n")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "heroes doc")
	gitRun(t, root, "checkout", "-q", "main")
	m := s.docPanel(&f.proj, issues, "/p/rd", "docs/ai/heroes.md", "", index)
	if !m.Missing || len(m.OnBranches) != 1 || m.OnBranches[0] != "work/ai/caller-fit" {
		t.Errorf("branch-only doc: missing %v on %v", m.Missing, m.OnBranches)
	}
}
