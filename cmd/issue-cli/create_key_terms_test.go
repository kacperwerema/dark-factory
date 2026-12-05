package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keyTermBoard is a small board whose common words (lead, queue, issue,
// status, board, check) are in many titles, so they are never key terms.
var keyTermBoard = []struct{ file, title, status string }{
	{"refill", "Lead tick refills the queue from stale roadmap epics", "in progress"},
	{"a", "Lead status shows the queue's blocked items", "done"},
	{"b", "Lead queue next names the issue it starts", "idea"},
	{"c", "Board check lists each issue's status colour", "done"},
	{"d", "Board cards get a status badge for the lead", "idea"},
	{"e", "Queue add refuses an issue already on the board", "done"},
	{"f", "Check script runs each issue's guided checks", "in design"},
	{"g", "Viewer serves the docs pages with a search box", "done"},
	{"h", "Memory search ranks facts by the words they share", "idea"},
	{"i", "Ship merges main and runs the checks before the fast-forward", "done"},
	{"j", "Telemetry report lists the slowest commands of the week", "testing"},
	{"k", "Worktree prune removes merged branches' folders", "done"},
}

const keyTermRefillSlug = "lead-tick-refills-the-queue-from-stale-roadmap-epics" // from its title

func keyTermProject(t *testing.T) (*Context, *bytes.Buffer, string) {
	t.Helper()
	proj := newTestProject(t)
	for _, is := range keyTermBoard {
		mustWrite(t, filepath.Join(proj.IssueDir, is.file+".md"),
			fmt.Sprintf("---\ntitle: %q\nstatus: %q\n---\nBody.\n", is.title, is.status))
	}
	ctx, out, _ := testContext(proj)
	return ctx, out, proj.IssueDir
}

// TestCreateWarnsOnAnOpenIssueSharingKeyTerms: a new title repeating the
// open issue's 4 rarest words (refill, stale, roadmap, epic) in other
// words names it with the close --duplicate-of line; the issue is still
// written.
func TestCreateWarnsOnAnOpenIssueSharingKeyTerms(t *testing.T) {
	ctx, out, dir := keyTermProject(t)
	if err := runCreate(ctx, []string{"--title", "Refill from roadmap epics once they go stale"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"⚠ Work on the board shares this title's key terms (",
		"- " + keyTermRefillSlug + " (in progress): 4 of 6 key terms (refill, roadmap, epic, stale)",
		"If it is the same work: issue-cli close refill-from-roadmap-epics-once-they-go-stale --duplicate-of " + keyTermRefillSlug,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("create output lacks %q:\n%s", want, got)
		}
	}
	readIssueFile(t, filepath.Join(dir, "refill-from-roadmap-epics-once-they-go-stale.md"))
}

// TestCreateStaysQuietOnAnUnrelatedTitle: ten titles on other topics, each
// sharing common words (lead, queue, issue, status, board) with the board,
// warn nothing.
func TestCreateStaysQuietOnAnUnrelatedTitle(t *testing.T) {
	for _, title := range []string{
		"Lead status counts the workers per project",
		"Queue drop asks for a reason",
		"Board filters issues by assignee",
		"Issue status history in the trace tab",
		"Doctor names a stale tmux socket",
		"Release cut tags the version and pushes it",
		"Critic findings link to the file and line",
		"Health snapshot keeps a week of disk numbers",
		"Payments page shows each month's invoices",
		"Lead check-in prints the queue's first item",
	} {
		t.Run(title, func(t *testing.T) {
			ctx, out, _ := keyTermProject(t)
			if err := runCreate(ctx, []string{"--title", title}); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); strings.Contains(got, "key terms") || strings.Contains(got, "--duplicate-of") {
				t.Errorf("warned on an unrelated title:\n%s", got)
			}
		})
	}
}

// TestCreateWarnsOnAQueueIdeaAndAnUnreleasedLine: an active queue idea
// and a shipped Unreleased line holding the key terms are named; a done
// queue item and a line outside ## Unreleased are not.
func TestCreateWarnsOnAQueueIdeaAndAnUnreleasedLine(t *testing.T) {
	ctx, out, dir := keyTermProject(t)
	if err := os.MkdirAll(filepath.Join(dir, ".queue"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, ".queue", "queue.json"), `{"next_id":3,"items":[
{"id":1,"idea":"Weekly digest mails the owner a summary of shipped work","state":"open"},
{"id":2,"idea":"Weekly digest mails a summary, older try","state":"done"}]}`)
	mustWrite(t, filepath.Join(filepath.Dir(dir), "CHANGELOG.md"), "# Changelog\n\nEntries go under `## Unreleased`.\n\n## Unreleased\n\n"+
		"- **Telemetry digest mails each week's summary** (factory/telemetry-digest). Details.\n\n## v1.0.0\n\n- **Weekly digest summary mails, released** (factory/old-digest)\n")
	if err := runCreate(ctx, []string{"--title", "Weekly digest mails a summary to the owner"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		`- queue item 1 (open): "Weekly digest mails the owner a summary of shipped work": 5 of 5 key terms`,
		`- Unreleased: "Telemetry digest mails each week's summary" (factory/telemetry-digest): 3 of 5 key terms (digest, mail, summary)`,
		"If this files that idea: issue-cli queue link 1 weekly-digest-mails-a-summary-to-the-owner (the lead's)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("create output lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"queue item 2", "old-digest"} {
		if strings.Contains(got, not) {
			t.Errorf("named %q:\n%s", not, got)
		}
	}
}

// TestKeyTermsSkipCommonWords: a word in more than 3% of a large board's
// titles is no key term, and a title with fewer than 3 key terms matches
// nothing.
func TestKeyTermsSkipCommonWords(t *testing.T) {
	df := map[string]int{"lead": 40, "queue": 31, "refill": 1, "stale": 2, "roadmap": 30}
	got := keyTerms("Lead queue refills stale roadmap", df, 1000)
	if strings.Join(got, ",") != "refill,stale,roadmap" {
		t.Errorf("keyTerms = %v", got)
	}
	if sh := sharedTerms([]string{"refill", "stale", "roadmap"}, "refill the stale queue"); sh != nil {
		t.Errorf("2 shared terms matched: %v", sh)
	}
}
