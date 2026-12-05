package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/clilog"
	"github.com/kacperwerema/dark-factory/internal/memory"
)

// The 2026-11-15 incident: --updates named a memory about a different fact
// (19% of the same words) and replaced its whole text. Under a third of the
// words in common, --updates prints the old text and refuses; --yes writes it.
func TestMemoryUpdatesRefusesAnUnrelatedFact(t *testing.T) {
	memoryAs(t, "")
	proj := goalsProject(t)
	ctx, out := goalsCtx(t, proj, false)
	old := "Routing (workflow.yaml routing:): every type starts on Claude since 2026-11-05. Codex is paused because its sandbox asks to approve each issue-cli and git write outside the worktree; it comes back once the owner picks routing: codex: writable/approval values."
	unrelated := "Routing picks a model as well as an agent (since 2026-11-15): a rule's model: is passed as --model to that rule's agent; with none, claude workers on docs and report start on claude-sonnet-5-5. The dispatch sidecar records model; compare with issue-cli stats --by-model."
	if sim := memory.Similarity(old, unrelated); sim >= memory.UpdateThreshold {
		t.Fatalf("fixture overlaps %.2f, want under %.2f", sim, memory.UpdateThreshold)
	}
	if err := runMemory(ctx, []string{"add", old}); err != nil {
		t.Fatal(err)
	}
	m := onlyMemory(t, proj)

	out.Reset()
	err := runMemory(ctx, []string{"add", unrelated, "--updates", m.ID})
	var un *memory.UnrelatedUpdateError
	if !errors.As(err, &un) {
		t.Fatalf("unrelated --updates: err %v, out %q", err, out.String())
	}
	msg := err.Error()
	for _, want := range []string{"nothing was written", old, "--supersedes " + m.ID, "--new", "--yes"} {
		assertContains(t, msg, want)
	}
	if got := onlyMemory(t, proj); got.Text != old {
		t.Fatalf("refused update still wrote: %q", got.Text)
	}

	// The same fact, better worded, still goes through without --yes.
	better := strings.Replace(old, "Codex is paused", "Codex stays paused", 1)
	if err := runMemory(ctx, []string{"add", better, "--updates", m.ID}); err != nil {
		t.Fatalf("a rewording refused: %v", err)
	}
	if got := onlyMemory(t, proj); got.Text != better {
		t.Fatalf("rewording not written: %q", got.Text)
	}

	out.Reset()
	if err := runMemory(ctx, []string{"add", unrelated, "--updates", m.ID, "--yes"}); err != nil {
		t.Fatalf("--yes: %v", err)
	}
	assertContains(t, out.String(), "✓ Updated "+m.ID)
	if got := onlyMemory(t, proj); got.Text != unrelated {
		t.Fatalf("--yes not written: %q", got.Text)
	}

	if err := runMemory(ctx, []string{"add", "x y z words", "--new", "--yes"}); err == nil {
		t.Error("--yes without --updates accepted")
	}
}

// The near-duplicate refusal names --new for a different fact, and warns
// that --updates overwrites the whole text.
func TestNearDuplicateRefusalNamesTheRightFlag(t *testing.T) {
	memoryAs(t, "")
	proj := goalsProject(t)
	ctx, _ := goalsCtx(t, proj, false)
	if err := runMemory(ctx, []string{"add", "The playtest runner needs Chrome for Testing on macOS"}); err != nil {
		t.Fatal(err)
	}
	first := onlyMemory(t, proj)
	err := runMemory(ctx, []string{"add", "The playtest runner needs Chrome for Testing on macOS and Linux"})
	var sim *memory.SimilarError
	if !errors.As(err, &sim) {
		t.Fatalf("near duplicate: %v", err)
	}
	lineWith := func(flag string) string {
		for _, l := range strings.Split(err.Error(), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), flag) {
				return l
			}
		}
		t.Fatalf("no %s line in:\n%s", flag, err)
		return ""
	}
	assertContains(t, lineWith("--new"), "a different fact")
	assertContains(t, lineWith("--updates "+first.ID), "the same fact")
	assertContains(t, lineWith("--updates "+first.ID), "whole text")
	assertContains(t, lineWith("--supersedes "+first.ID), "no longer true")
	if strings.Contains(lineWith("--updates "+first.ID), "different") {
		t.Errorf("--updates offered for a different fact: %q", lineWith("--updates "+first.ID))
	}
}

// Sweep o-20261129-b3fe: a refused --updates left the clilog with exit 1
// and err_class other, no reason, and a superseded or out-of-scope id was
// not refused at all. Each refusal names why on stderr and as the clilog
// line's rule, and writes nothing.
func TestMemoryAddUpdatesNamesWhyItRefuses(t *testing.T) {
	f := newCallLogFixture(t, "in progress", "agent-cli-sample", "")
	memoryAs(t, "worker:cli/sample")
	store := memory.ProjectStore(filepath.Join(f.root, "issues"))
	now := time.Now()
	add := func(text, scope string, opt memory.AddOptions) memory.Memory {
		t.Helper()
		res, err := store.Add(memory.Draft{Text: text, Kind: "fact", Project: "demo", Author: "owner", Scope: scope}, opt, now)
		if err != nil {
			t.Fatal(err)
		}
		return res.Memory
	}
	old := add("The sample runner reads its port from the demo config file", "", memory.AddOptions{})
	newer := add("The sample runner reads its port from the demo environment instead", "", memory.AddOptions{Mode: memory.ModeSupersedes, Target: old.ID})
	lead := add("Leads keep the demo queue short before the weekly review", memory.ScopeLead, memory.AddOptions{Mode: memory.ModeNew})
	other := add("Another agent keeps its demo scratch notes in its own scope", memory.AgentScope("agent-someone-else"), memory.AddOptions{Mode: memory.ModeNew})

	cases := []struct {
		name, id, text, rule string
		want                 []string
	}{
		{"unknown id", "m-000000", "The sample runner reads its port from the demo config file again", "memory/updates_unknown_id", []string{"no such memory", "memory list --all"}},
		{"superseded", old.ID, "The sample runner reads its port from the demo config file now", "memory/updates_not_valid", []string{"superseded by " + newer.ID, "--updates " + newer.ID}},
		{"lead scope", lead.ID, "Leads keep the demo queue short before each weekly review", "memory/updates_lead_scope", []string{"lead scope"}},
		{"other agent's scope", other.ID, "Another agent keeps its demo scratch notes in its own private scope", "memory/updates_scope", []string{"can't read"}},
		{"unrelated text", newer.ID, "Workers merge main before shipping and never rebase a shared branch", "memory/updates_unrelated", []string{"nothing was written"}},
	}
	log := clilog.ProjectPath(f.root)
	for _, c := range cases {
		before := len(readRecords(t, log))
		_, err := runLogged(t, "--project", "demo", "memory", "add", c.text, "--updates", c.id)
		if err == nil {
			t.Fatalf("%s: --updates %s accepted", c.name, c.id)
		}
		if code := processExitCode(err); code == 0 {
			t.Errorf("%s: exit 0", c.name)
		}
		assertContains(t, err.Error(), "refused: --updates "+c.id+": ")
		for _, w := range c.want {
			assertContains(t, err.Error(), w)
		}
		recs := readRecords(t, log)
		if len(recs) != before+1 {
			t.Fatalf("%s: %d new clilog records, want 1", c.name, len(recs)-before)
		}
		if r := recs[len(recs)-1]; r.Rule != c.rule || r.Exit == nil || *r.Exit == 0 {
			t.Errorf("%s: clilog record %+v, want rule %s and a non-zero exit", c.name, r, c.rule)
		}
	}
	set, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []memory.Memory{old, newer, lead, other} {
		if got := set.Get(m.ID); got == nil || got.Text != m.Text {
			t.Errorf("refused --updates still wrote %s: %+v", m.ID, got)
		}
	}
}
