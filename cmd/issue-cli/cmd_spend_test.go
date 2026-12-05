package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// spendFixture writes a Marketing worker's transcript (in the seo-pass
// worktree) and the CEO's, under a fresh CLAUDE_CONFIG_DIR, and prices.
func spendFixture(t *testing.T, proj *tracker.Project) {
	t.Helper()
	spend.ResetCache()
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	write := func(cwd, file string, lines ...string) {
		folder := bench.TranscriptFolders(filepath.Join(claude, "projects"), cwd)[0]
		os.MkdirAll(folder, 0o755)
		mustWrite(t, filepath.Join(folder, file), strings.Join(lines, "\n")+"\n")
	}
	line := func(id string, in int) string {
		return `{"type":"assistant","timestamp":"2026-10-28T09:00:00Z","message":{"id":"` + id + `","model":"claude-test","usage":{"input_tokens":` + strconv.Itoa(in) + `}}}`
	}
	write(filepath.Join(proj.Root(), ".worktrees", "seo-pass"), "w.jsonl", line("a", 1500000))
	write(proj.Root(), "ceo.jsonl", `{"type":"agent-name","agentName":"lead-acme","sessionId":"x"}`, line("b", 2000))
	write(proj.Root(), "me.jsonl", line("c", 30))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.MkdirAll(filepath.Dir(spend.PricesPath()), 0o755)
	mustWrite(t, spend.PricesPath(), "prices:\n  claude-test: {in: 2, out: 10}\n")
}

func TestSpendCommand(t *testing.T) {
	proj := goalsProject(t)
	proj.Departments[0].Budget = &tracker.Budget{USD: 2, Period: "week"}
	spendFixture(t, proj)
	ctx, out := goalsCtx(t, proj, false)
	if err := runSpend(ctx, nil); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	assertContains(t, s, "Spend by week since 2026-10-05 (estimates")
	assertContains(t, s, "== HQ · incl. product, marketing ==")
	assertContains(t, s, "== Marketing ==\nBudget: $3.00 of $2.00 this week (est.) · over (shown only, nothing is blocked)")
	assertContains(t, s, "this week (2026-10-26)   1.5M tokens · $3.00 est.")
	assertContains(t, s, "    seo-pass  1.5M tokens · $3.00 est.")
	assertContains(t, s, "Unattributed (sessions in the project folder with no agent name, yours): 30 tokens")

	out.Reset()
	if err := runSpend(ctx, []string{"marketing"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "== HQ") {
		t.Error("one box only")
	}
	if err := runSpend(ctx, []string{"nope"}); err == nil || !strings.Contains(err.Error(), "boxes: hq, product, marketing") {
		t.Errorf("err = %v", err)
	}

	ctx, out = goalsCtx(t, proj, true)
	if err := runSpend(ctx, []string{"hq"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), `"rolled_from": [`)
}

func TestSpendCommandNoPricesNoTranscripts(t *testing.T) {
	proj := goalsProject(t)
	spend.ResetCache()
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	ctx, out := goalsCtx(t, proj, false)
	if err := runSpend(ctx, nil); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "No spend recorded yet")

	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	folder := bench.TranscriptFolders(filepath.Join(claude, "projects"), proj.Root())[0]
	os.MkdirAll(folder, 0o755)
	mustWrite(t, filepath.Join(folder, "s.jsonl"), `{"type":"agent-name","agentName":"lead-acme-marketing"}`+"\n"+`{"type":"assistant","timestamp":"2026-10-28T09:00:00Z","message":{"id":"z","model":"claude-new","usage":{"output_tokens":5}}}`+"\n")
	out.Reset()
	if err := runSpend(ctx, []string{"marketing"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "5 tokens · cost unknown")
	assertContains(t, out.String(), "No price for claude-new: cost is unknown for their tokens. Add them to "+spend.PricesPath())
}

func TestDepartmentShowSpendLine(t *testing.T) {
	proj := goalsProject(t)
	spendFixture(t, proj)
	ctx, out := goalsCtx(t, proj, false)
	if err := runDepartment(ctx, []string{"show", "marketing"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "Spend: 1.5M tokens · $3.00 est. this week · 4 weeks: 1.5M / 0 / 0 / 0 (issue-cli spend marketing)")
	ctx, out = goalsCtx(t, proj, true)
	if err := runDepartment(ctx, []string{"show", "hq"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), `"spend": {`)
}

func TestSpendContextPrintsBoxesAndTopSessions(t *testing.T) {
	proj := goalsProject(t)
	spendFixture(t, proj)
	ctx, out := goalsCtx(t, proj, false)
	if err := runSpend(ctx, []string{"--context"}); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	assertContains(t, s, "Context per turn since 2026-10-22 (7 days; Claude Code transcripts on this machine, main sessions only)")
	assertContains(t, s, "Workers: 1 session · 1 turn · floor 1.5M · turn median 1.5M, max 1.5M · 0 compactions · floor share 100% of 1.5M read")
	assertContains(t, s, "Leads:   1 session · 1 turn · floor 2k")
	assertContains(t, s, "== Marketing ==\n  1 session · 1 turn · floor 1.5M")
	assertContains(t, s, "== HQ · incl. product, marketing ==\n  2 sessions · 2 turns · floor 2k")
	assertContains(t, s, "Unattributed (yours): 1 session · 1 turn · floor 30")
	assertContains(t, s, "Top 5 sessions by context read:")
	assertContains(t, s, "  seo-pass  1 turn · floor 1.5M · turn median 1.5M, max 1.5M · 0 compactions · 1.5M read")
	assertContains(t, s, "  lead-acme  1 turn · floor 2k")
	assertContains(t, s, "  yours  1 turn · floor 30")

	// One box lists its own top sessions; --days narrows the window.
	out.Reset()
	if err := runSpend(ctx, []string{"--context", "marketing", "--days", "1"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "since 2026-10-28 (1 days")
	assertContains(t, out.String(), "  seo-pass  1 turn")
	if strings.Contains(out.String(), "== HQ") {
		t.Error("one box only")
	}
	if err := runSpend(ctx, []string{"--days", "3"}); err == nil || !strings.Contains(err.Error(), "--days goes with --context") {
		t.Errorf("--days alone: err = %v", err)
	}
	if err := runSpend(ctx, []string{"--context", "--days", "0"}); err == nil {
		t.Error("--days 0 accepted")
	}

	// --since/--until read a window, as --kinds does; an RFC 3339 time
	// with an offset takes its seconds or leaves them out.
	out.Reset()
	if err := runSpend(ctx, []string{"--context", "--since", "2026-10-28T09:30+01:00", "--until", "2026-10-28T10:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "Context per turn, 2026-10-28 08:30 → 2026-10-28 10:00 (0.1 days); Claude Code transcripts")
	assertContains(t, out.String(), "Workers: 1 session · 1 turn · floor 1.5M")
	out.Reset()
	if err := runSpend(ctx, []string{"--context", "--since", "2026-10-28T10:30+01:00"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "No session of this project in the window.")
	if err := runSpend(ctx, []string{"--context", "--since", "2026-10-28T09:30"}); err == nil || !strings.Contains(err.Error(), "2026-11-11T20:00+01:00") {
		t.Errorf("--since without an offset: err = %v", err)
	}
	if err := runSpend(ctx, []string{"--context", "--days", "2", "--since", "2026-10-28"}); err == nil {
		t.Error("--days and --since together accepted")
	}
	jctx, jout := goalsCtx(t, proj, true)
	if err := runSpend(jctx, []string{"--context", "--since", "2026-10-28", "--until", "2026-10-28"}); err != nil {
		t.Fatal(err)
	}
	var rep spend.ContextReport
	if err := json.Unmarshal(jout.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Days != 0 || rep.Until.Sub(rep.Since) != 24*time.Hour || rep.All.Sessions != 3 {
		t.Errorf("json window: days %d, %v → %v, %d sessions", rep.Days, rep.Since, rep.Until, rep.All.Sessions)
	}

	// Plain spend names --context.
	out.Reset()
	if err := runSpend(ctx, nil); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "Context floor and turn size, per box and session: issue-cli spend --context")

	ctx, out = goalsCtx(t, proj, true)
	if err := runSpend(ctx, []string{"--context"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), `"floor_share": 1`)
	assertContains(t, out.String(), `"floor_tokens": 1500000`)
}

func TestSpendContextPrintsTheFloorByPart(t *testing.T) {
	proj := goalsProject(t)
	parts := &spend.FloorParts{System: 3300, Tools: 27200, MCP: 90, ClaudeMD: 4700, Skills: 9800, Brief: 9500, Other: 3000,
		ToolSizes: []spend.NamedTokens{{Name: "Artifact", Tokens: 13100}, {Name: "mcp__srv__q", Tokens: 9000}, {Name: "SendFeedback", Tokens: 2000}, {Name: "Workflow", Tokens: 1900}, {Name: "Bash", Tokens: 1200}},
		Files:     []spend.NamedTokens{{Name: spend.FileGlobal, Tokens: 2200}, {Name: spend.FileProject, Tokens: 1700}, {Name: spend.FileMemory, Tokens: 800}},
		BriefKind: spend.BriefLead, BriefSections: []spend.NamedTokens{{Name: spend.SectionRole, Tokens: 4700}, {Name: spend.SectionPins, Tokens: 1200}, {Name: spend.SectionHandoffNote, Tokens: 3600}}}
	lead := spend.ContextSession{Agent: "lead-acme", Lead: true, Start: time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC), Turns: 2, Floor: 60700, Parts: parts, Median: 61000, Max: 70000, Context: 130700}
	stats := spend.SumContext([]spend.ContextSession{lead})
	old := loadContext
	loadContext = func(*Context, spendWindow, int) *spend.ContextReport {
		return &spend.ContextReport{Days: 7, All: stats, Leads: stats, Top: []spend.ContextSession{lead},
			Boxes: []*spend.ContextBox{{Key: "hq", Name: "HQ", ContextStats: stats, Top: []spend.ContextSession{lead}}}}
	}
	t.Cleanup(func() { loadContext = old })
	ctx, out := goalsCtx(t, proj, false)
	if err := runSpend(ctx, []string{"--context"}); err != nil {
		t.Fatal(err)
	}
	split := "system 3.3k · tools 27.2k (Artifact 13.1k, SendFeedback 2k, Workflow 1.9k) · MCP 90 · CLAUDE.md 4.7k (global 2.2k, project 1.7k, memory 800) · skills 9.8k · brief 9.5k · other 3k"
	assertContains(t, out.String(), "Leads:   1 session · 2 turns · floor 60.7k")
	assertContains(t, out.String(), "\n         floor by part (median of 1 session, est. ±10%): "+split+"\n")
	assertContains(t, out.String(), "  lead-acme  2 turns · floor 60.7k")
	assertContains(t, out.String(), "\n      floor: "+split+"\n")
	sections := "role 4.7k · pins 1.2k · handoff note 3.6k"
	assertContains(t, out.String(), "\n         lead brief by section (median of 1 session): "+sections+"\n")
	assertContains(t, out.String(), "\n      lead brief: "+sections+"\n")
	if strings.Contains(out.String(), "Workers: 0 sessions · 0 turns · floor 0 · turn median 0, max 0 · 0 compactions · 0 read\n         floor") {
		t.Error("a floor-by-part line under workers without a split")
	}
	out.Reset()
	if err := runSpend(ctx, []string{"--context", "hq"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "\n  floor by part (median of 1 session, est. ±10%): "+split+"\n")
}
