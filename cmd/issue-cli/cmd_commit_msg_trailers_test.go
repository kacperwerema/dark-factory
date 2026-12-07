package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/standin"
)

const coAuthor = "Co-Authored-By: A <a@example.com>\n"

// recordNA writes value as the line catalog-na records in dir's git dir.
func recordNA(t *testing.T, dir, value string) string {
	t.Helper()
	path, err := catalogNAPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// The lines the hook adds (a recorded Catalog: n/a, the session's Refs:)
// go at the top of the trailer block, above Co-Authored-By, not below it.
func TestCommitMsgAddsItsLinesAboveCoAuthoredBy(t *testing.T) {
	proj, _, _ := makeProofFixture(t, "2026-10-23")
	requireCommitReference(t, proj)
	dir := filepath.Dir(proj.WorkflowFile)
	onWorkBranch(t, dir)
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "cli/sample")
	record := recordNA(t, dir, "n/a sample-entry only a constant")

	after, out := runHookOn(t, proj, commitSubject+coAuthor, false)
	want := commitSubject + "Refs: cli/sample\nCatalog: n/a sample-entry only a constant\n" + coAuthor
	if after != want {
		t.Errorf("the added lines aren't above Co-Authored-By:\n%q\nwant\n%q", after, want)
	}
	assertContains(t, out, "note: added Catalog: n/a sample-entry only a constant to the message")
	if _, err := os.Stat(record); err == nil {
		t.Error("the record stayed after the line went into the message")
	}
}

// An --amend (or a hand-pasted line) hands the hook a message that holds
// the line already, often in its own paragraph above Co-Authored-By, which
// git's trailer block (the last paragraph) doesn't see: the hook adds
// neither line a second time, and still drops the record.
func TestCommitMsgDoesNotAddALineTheMessageHolds(t *testing.T) {
	proj, _, _ := makeProofFixture(t, "2026-10-23")
	requireCommitReference(t, proj)
	dir := filepath.Dir(proj.WorkflowFile)
	onWorkBranch(t, dir)
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "cli/sample")

	for _, msg := range []string{
		commitSubject + "Catalog: n/a sample-entry only a constant\nRefs: cli/sample\n\n" + coAuthor,
		commitSubject + "Catalog: n/a sample-entry only a constant\n\nRefs: cli/sample\n\n" + coAuthor,
		commitSubject + "Refs: cli/sample\nCatalog: n/a sample-entry only a constant\n" + coAuthor,
		commitSubject + coAuthor + "Catalog: n/a sample-entry only a constant\nRefs: cli/sample\n",
	} {
		record := recordNA(t, dir, "n/a sample-entry only a constant")
		after, out := runHookOn(t, proj, msg, false)
		if after != msg {
			t.Errorf("message changed:\n%q\n→\n%q", msg, after)
		}
		if strings.Contains(out, "note: added") {
			t.Errorf("the hook says it added a line the message holds:\n%s", out)
		}
		if _, err := os.Stat(record); err == nil {
			t.Errorf("the record stayed though the message holds its line:\n%q", msg)
		}
	}
}

// The hook script adds a recorded line itself when the issue-cli on PATH
// is older than catalog-na: above Co-Authored-By, and not again when the
// message holds it in any paragraph.
func TestCommitMsgHookScriptPlacesTheRecordedLine(t *testing.T) {
	dir := t.TempDir()
	onWorkBranch(t, dir)
	hook := filepath.Join(t.TempDir(), "commit-msg")
	// not a stand-in: the hook script under test
	if err := os.WriteFile(hook, []byte(commitMsgScript), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	standin.Write(t, filepath.Join(bin, "issue-cli"), "echo \"unknown workflow subcommand: $2\" >&2; exit 1\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	run := func(msg string) string {
		t.Helper()
		record := recordNA(t, dir, "n/a sample-entry only a constant")
		file := commitMsgFile(t, msg)
		cmd := exec.Command("sh", hook, file)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("hook: %v\n%s", err, out)
		}
		if _, err := os.Stat(record); err == nil {
			t.Errorf("the record stayed:\n%q", msg)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if after, want := run(commitSubject+coAuthor), commitSubject+"Catalog: n/a sample-entry only a constant\n"+coAuthor; after != want {
		t.Errorf("the line isn't above Co-Authored-By:\n%q\nwant\n%q", after, want)
	}
	held := commitSubject + "Catalog: n/a sample-entry only a constant\n\n" + coAuthor
	if after := run(held); after != held {
		t.Errorf("a line the message holds was added again:\n%q", after)
	}
}
