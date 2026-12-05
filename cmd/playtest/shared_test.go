package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/health"
)

// sharedSession is a session on the basic scenario whose steps each say
// something about whether the next step may share their board.
const sharedSession = `session: shared
issue: x/y
scenario: basic
session_checks:
  viewports: [1440x900]
steps:
  - id: TP1
    title: reads the board
    setup:
      - open: /p/{project}/
    checks:
      - visible: issues.page
  - id: TP2
    title: reads it again, on TP1's board
    setup:
      - open: /p/{project}/
    checks:
      - visible: issues.page
  - id: TP3
    title: moves an issue, which posts from the page
    setup:
      - open: /p/{project}/issue/ui/dark-mode-toggle
    act:
      - select: { target: station.field.status, value: backlog }
      - wait_for: { visible: station.move_preview, ms: 6000 }
      - click: station.move_preview.go
      - wait_for: { text_contains: { target: station.move_preview, text: "Moved to backlog" }, ms: 8000 }
    checks:
      - issue: { slug: ui/dark-mode-toggle, field: status, equals: backlog }
  - id: TP4
    title: reads a fresh board
    setup:
      - open: /p/{project}/
    checks:
      - count: { pattern: issues.crate.ui/dark-mode-toggle, within: issues.shelf.backlog, equals: 0 }
  - id: TP5
    title: writes an issue on TP4's board, which then holds that setup
    setup:
      - write: { path: issues/UI/new-card.md, text: "---\ntitle: New card\nstatus: idea\nsystem: UI\n---\n" }
      - open: /p/{project}/
    checks:
      - exists: issues.crate.ui/new-card
  - id: TP6
    title: the same setup, skipped on TP5's board
    setup:
      - write: { path: issues/UI/new-card.md, text: "---\ntitle: New card\nstatus: idea\nsystem: UI\n---\n" }
      - open: /p/{project}/
    checks:
      - exists: issues.crate.ui/new-card
  - id: TP7
    title: fails on a fresh board (TP6's holds a setup TP7 doesn't run)
    setup:
      - open: /p/{project}/
    checks:
      - count: { pattern: issues.crate.*, within: issues.shelf.backlog, equals: 99 }
  - id: TP8
    title: reads a fresh board after the failure
    setup:
      - open: /p/{project}/
    checks:
      - absent: issues.crate.ui/new-card
`

var stepLogBoard = regexp.MustCompile(`scenario \S+ at (\S+) \(board (\S+)\)`)

// stepBoards reads each step run's scenario root and board URL from its log.
func stepBoards(t *testing.T, res *Results) (roots, bases []string) {
	t.Helper()
	for _, st := range res.Steps {
		for _, v := range st.Viewports {
			log, err := os.ReadFile(v.Log)
			if err != nil {
				t.Fatal(err)
			}
			m := stepLogBoard.FindSubmatch(log)
			if m == nil {
				t.Fatalf("%s: no scenario line in its log:\n%s", st.ID, log)
			}
			roots, bases = append(roots, string(m[1])), append(bases, string(m[2]))
		}
	}
	return roots, bases
}

// sharedLines is a step log's "shared board:" lines.
func sharedLines(log []byte) string {
	var lines []string
	for _, l := range strings.Split(string(log), "\n") {
		if strings.HasPrefix(l, "shared board:") {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

// assertAllStopped: once ux-test returns, no board it started answers and no
// scenario folder it staged is left.
func assertAllStopped(t *testing.T, roots, bases []string) {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	for i := range roots {
		if _, err := os.Stat(roots[i]); !os.IsNotExist(err) {
			t.Errorf("scenario folder %s left after the run (%v)", roots[i], err)
		}
		if resp, err := client.Get(bases[i] + "/"); err == nil {
			resp.Body.Close()
			t.Errorf("board %s still answers after the run", bases[i])
		}
	}
}

// TestSharedBoard: a step hands its board to the next only when it left it
// unchanged past a leading setup the next step repeats (and then skips); a
// step that posts from its page or fails, or a next step that doesn't
// repeat the setup, gets a fresh board, and nothing is left running.
// -fresh stages one board per step run.
func TestSharedBoard(t *testing.T) {
	r, b := newTestRunner(t)
	p := filepath.Join(t.TempDir(), "shared.yaml")
	if err := os.WriteFile(p, []byte(sharedSession), 0o644); err != nil {
		t.Fatal(err)
	}
	s, errs := LoadSession(p)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var out bytes.Buffer
	r.Out = &out
	res, _, err := r.UXTest(b, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range res.Steps {
		want := StatusPass
		if st.ID == "TP7" {
			want = StatusFail
		}
		if st.Status != want {
			t.Errorf("%s: %s, want %s (%+v)", st.ID, st.Status, want, st.Viewports[0])
		}
	}
	roots, bases := stepBoards(t, res)
	// TP1-TP3 share a board; TP3 posted, so TP4 gets a new one, which TP5
	// and TP6 share (TP6 skips the write TP5 ran); TP7 runs no such setup
	// and fails, so TP7 and TP8 get one each.
	same := [][2]int{{0, 1}, {1, 2}, {3, 4}, {4, 5}}
	differ := [][2]int{{2, 3}, {5, 6}, {6, 7}}
	for _, pr := range same {
		if roots[pr[0]] != roots[pr[1]] {
			log, _ := os.ReadFile(res.Steps[pr[0]].Viewports[0].Log)
			t.Errorf("TP%d and TP%d should share a board: %s, %s; TP%d's log:\n%s", pr[0]+1, pr[1]+1, roots[pr[0]], roots[pr[1]], pr[0]+1, sharedLines(log))
		}
	}
	for _, pr := range differ {
		if roots[pr[0]] == roots[pr[1]] {
			t.Errorf("TP%d must not hand its board to TP%d: both on %s", pr[0]+1, pr[1]+1, roots[pr[0]])
		}
	}
	for i, why := range map[int]string{
		2: "not shared on: the page sent POST",
		5: "it already ran this step's first 1 action(s)",
		6: "not shared on: the step failed",
	} {
		log, _ := os.ReadFile(res.Steps[i].Viewports[0].Log)
		if !strings.Contains(string(log), "shared board: "+why) {
			t.Errorf("TP%d's log doesn't say %q:\n%s", i+1, why, sharedLines(log))
		}
	}
	if !strings.Contains(out.String(), "boards: 4 staged, 4 reused by a later step") {
		t.Errorf("summary line missing or wrong:\n%s", out.String())
	}
	assertAllStopped(t, roots, bases)

	// -fresh: the old way, one board per step run.
	out.Reset()
	r.Fresh = true
	res, _, err = r.UXTest(b, s, map[string]bool{"TP1": true, "TP2": true})
	if err != nil {
		t.Fatal(err)
	}
	roots, bases = stepBoards(t, res)
	if roots[0] == roots[1] {
		t.Errorf("-fresh shared a board: %s", roots[0])
	}
	if !strings.Contains(out.String(), "boards: 2 staged, 0 reused") {
		t.Errorf("-fresh summary line missing or wrong:\n%s", out.String())
	}
	assertAllStopped(t, roots, bases)
}

// TestSharedBoardFingerprint: a file made, changed or removed under the
// scenario shows in the diff, named; the tmux dir, proj/.health and the
// board's own clilog don't.
func TestSharedBoardFingerprint(t *testing.T) {
	root := t.TempDir()
	sc := &Scenario{Root: root}
	write := func(rel, text string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	print := func() fingerprint {
		t.Helper()
		fp, err := sc.fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return fp
	}
	write("proj/issues/a.md", "a")
	write("proj/gone.md", "g")
	write("proj/.git/HEAD", "ref: refs/heads/main\n")
	base := print()
	write("tmux/socket-ish", "s")
	write("proj/.health/snapshots/today.json", "{}")
	write("proj/.agent-logs/clilog.jsonl", "{}\n")
	write("proj/.git/issue-cli-gitcache.jsonl", "{}\n")
	if d := base.diff(print()); d != "" {
		t.Errorf("the tmux dir, proj/.health, the board's clilog and the git cache count as changes: %s", d)
	}
	write("proj/.agent-logs/worker/clilog.jsonl", "{}\n")
	if d := base.diff(print()); !strings.Contains(d, "proj/.agent-logs/worker/clilog.jsonl") {
		t.Errorf("a worker's log under proj/.agent-logs doesn't count: %q", d)
	}
	base = print()
	write("proj/issues/a.md", "changed")
	write("proj/new.md", "n")
	if err := os.Remove(filepath.Join(root, "proj/gone.md")); err != nil {
		t.Fatal(err)
	}
	d := base.diff(print())
	for _, want := range []string{"proj/issues/a.md", "proj/new.md", "proj/gone.md (gone)"} {
		if !strings.Contains(d, want) {
			t.Errorf("diff %q doesn't name %s", d, want)
		}
	}
}

// TestSharedBoardFingerprintSkipsCLIStartup: the board's daily health
// snapshot runs the cli family, which makes and removes its run folder
// under the scenario's state (health.CLIStartupDir); that must not count
// as a step's change, or no step shares a board. machine/'s other files do.
func TestSharedBoardFingerprintSkipsCLIStartup(t *testing.T) {
	root := t.TempDir()
	sc := &Scenario{Root: root}
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	if err := os.MkdirAll(filepath.Join(root, "state", "ai-workflow-engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	print := func() fingerprint {
		t.Helper()
		fp, err := sc.fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return fp
	}
	base := print()
	dir, err := health.CLIStartupDir(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		t.Fatalf("run folder %s is outside the scenario %s", dir, root)
	}
	if err := os.MkdirAll(filepath.Join(dir, "state", "ai-workflow-engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state", "ai-workflow-engine", "viewer.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := base.diff(print()); d != "" {
		t.Errorf("a cli-startup run folder changes the fingerprint: %s", d)
	}
	mid := print()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if d := mid.diff(print()); d != "" {
		t.Errorf("removing a cli-startup run folder changes the fingerprint: %s", d)
	}
	clean := filepath.Join(root, "state", "ai-workflow-engine", "machine", "clean.json")
	if err := os.WriteFile(clean, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := base.diff(print()); !strings.Contains(d, "machine/clean.json") {
		t.Errorf("a file beside cli-startup under machine/ doesn't count: %q", d)
	}
}

// TestSwitchLogNeverFails: the board's output must keep flowing after the
// step log it went to is closed, or a full pipe hangs the board.
func TestSwitchLogNeverFails(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "step.log"))
	if err != nil {
		t.Fatal(err)
	}
	l := &switchLog{w: f}
	f.Close()
	if n, err := l.Write([]byte("board line\n")); err != nil || n != 11 {
		t.Errorf("write to a closed step log = %d, %v; want 11, nil", n, err)
	}
	var next bytes.Buffer
	l.set(&next)
	_, _ = l.Write([]byte("next step\n"))
	if next.String() != "next step\n" {
		t.Errorf("after set the output goes to %q", next.String())
	}
}
