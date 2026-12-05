package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/standin"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// queueCallsBoard is a project with n queue items of every kind a verdict
// asks git or tmux about: started (with work branches, the first
// one's worker live), done with no SHA and no branch, done with a branch ahead
// of main, waiting on a --merged blocker that is ahead of main (with an
// earlier branch head recorded), and waiting on one that is on main. calls
// empties the log and returns what it held.
func queueCallsBoard(t *testing.T, n int) (proj *tracker.Project, calls func() []string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	has, list := agentrun.HasSession, agentrun.ListSessions
	proj = makeAutostartProject(t)
	agentrun.HasSession, agentrun.ListSessions = has, list // the real ones, on a stand-in tmux
	root := filepath.Dir(proj.IssueDir)
	os.WriteFile(proj.WorkflowFile, []byte("statuses:\n  - name: \"backlog\"\n  - name: \"in progress\"\n  - name: \"shipping\"\n  - name: \"done\"\n"), 0o644)
	base, tip := queueShipRepo(t, root, "main", "base")
	queueGit(t, root, "checkout", "-q", "-b", "landed")
	queueGit(t, root, "commit", "-q", "--allow-empty", "-m", "feat: landed")
	landed := queueGit(t, root, "rev-parse", "HEAD")
	queueGit(t, root, "checkout", "-q", "main")
	queueGit(t, root, "merge", "-q", "--ff-only", "landed")

	var items []queue.Item
	var live []string
	var refs strings.Builder
	add := func(slug, status string, it queue.Item) {
		path := filepath.Join(proj.IssueDir, slug+".md")
		if err := os.WriteFile(path, []byte("---\ntitle: \""+slug+"\"\nstatus: \""+status+"\"\n---\n\nBody.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if it.State != "" {
			it.ID, it.Slug, it.Quote, it.AddedAt = len(items)+1, slug, queueWords, time.Now()
			items = append(items, it)
		}
	}
	for i := range n {
		slug := func(kind string) string { return fmt.Sprintf("%s-%d", kind, i) }
		add(slug("run"), "in progress", queue.Item{State: queue.Started})
		if i == 0 {
			live = append(live, tracker.AgentSessionName(slug("run")))
		}
		add(slug("gone"), "done", queue.Item{State: queue.Done, DoneAt: time.Now()})
		add(slug("away"), "done", queue.Item{State: queue.Done, DoneAt: time.Now(), Note: queue.NotOnMain})
		add(slug("ahead"), "shipping", queue.Item{})
		add(slug("waits"), "backlog", queue.Item{State: queue.Open, BlockedOn: []string{slug("ahead")}, BlockedOnMerged: []string{slug("ahead")}})
		add(slug("onmain"), "shipping", queue.Item{})
		add(slug("ready"), "backlog", queue.Item{State: queue.Open, BlockedOn: []string{slug("onmain")}, BlockedOnMerged: []string{slug("onmain")}})
		for kind, sha := range map[string]string{"run": tip, "away": tip, "ahead": tip, "onmain": landed} {
			fmt.Fprintf(&refs, "create refs/heads/work/%s %s\n", slug(kind), sha)
		}
		stats := fmt.Sprintf(`{"transitions":[{"status":"shipping","branch_head":"%s"}],"dispatches":[{"base_branch":"main","base_sha":"%s"}]}`, tip, base)
		for _, kind := range []string{"ahead", "onmain"} {
			if err := os.WriteFile(filepath.Join(proj.IssueDir, slug(kind)+".stats.json"), []byte(stats), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command(git, "-C", root, "update-ref", "--stdin")
	cmd.Stdin = strings.NewReader(refs.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-ref: %v\n%s", err, out)
	}
	if err := queue.Update(proj.IssueDir, func(q *queue.Queue) error {
		q.Items, q.NextID = items, len(items)+1
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	log, sessions := filepath.Join(bin, "calls.log"), filepath.Join(bin, "sessions")
	var rows strings.Builder
	for _, name := range live {
		fmt.Fprintln(&rows, strings.Join([]string{name, "1", root}, "|:|"))
	}
	if err := os.WriteFile(sessions, []byte(rows.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	standin.Write(t, filepath.Join(bin, "git"), "echo \"git $*\" >> \"${0%/*}/calls.log\"\nexec '"+git+"' \"$@\"\n")
	standin.Write(t, filepath.Join(bin, "tmux"), `echo "tmux $*" >> "${0%/*}/calls.log"
case "$1" in
list-sessions) cat "${0%/*}/sessions" ;;
has-session) name="${3#=}"; grep -q "^${name%:}|" "${0%/*}/sessions" ;;
*) exit 1 ;;
esac
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return proj, func() []string {
		data, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

// The child processes of a queue read don't grow with the queue: one read
// of git and one of tmux answer every item. queue next also reads each live
// worker's screen for limit messages, so the board has one live worker at
// every size: that read follows the live sessions, not the queue
// (cli/issue-cli-queue-takes-2-s-of-cpu-where-autostart-next-takes-half-…).
func TestQueueReadsDontGrowWithTheQueue(t *testing.T) {
	for _, args := range [][]string{{"list"}, {"next"}} {
		t.Run(args[0], func(t *testing.T) {
			var first []string
			for _, n := range []int{1, 5, 13} {
				proj, calls := queueCallsBoard(t, n)
				calls()
				out, err := runQ(t, proj, args...)
				if err != nil {
					t.Fatalf("queue %v: %v", args, err)
				}
				got := calls()
				t.Logf("%d of each kind: %d child processes", n, len(got))
				if first == nil {
					first = got
				} else if len(got) != len(first) {
					t.Errorf("queue %s: %d child processes for %d of each kind, %d for 1:\n%s", args[0], len(got), n, len(first), strings.Join(got, "\n"))
				}
				if args[0] != "list" {
					continue
				}
				// The answers are those of a read per item.
				assertContains(t, out, fmt.Sprintf("%d open (%d blocked) · %d started (%d live, %d no live worker)", 2*n, n, n, 1, n-1))
				for i := range n {
					assertContains(t, out, fmt.Sprintf("waits-%d · waits for ahead-%d on main", i, i))
					assertContains(t, out, fmt.Sprintf("ready-%d · cleared: onmain-%d on main at ", i, i))
					assertContains(t, out, fmt.Sprintf("[x] done (not on main) away-%d", i))
					assertContains(t, out, fmt.Sprintf("[x] (no sha) gone-%d", i))
				}
			}
		})
	}
}
