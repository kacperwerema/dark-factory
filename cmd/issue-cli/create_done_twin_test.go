package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/memory"
)

// The done originals of queue items 444 and 445 (retro sweep o-20261120-3387
// item N4): the sweep report f9bc's follow-ups 1 and 2, shipped on 11-17.
const (
	twinScored = "---\ntitle: \"Memory usefulness is scored only at statuses where a lift is possible, not 20 no-help stages at idea\"\nstatus: \"done\"\nsystem: \"Factory\"\n---\n## Why\n\nFrom the sweep report f9bc (issues/.outputs/files/product/o-20261117-f9bc-report.md), item 1: its Why and Evidence lines are the brief.\n"
	twinMix    = "---\ntitle: \"memory show and the Unhelpful list show the status mix, so an empty score is visible before anyone forgets a memory\"\nstatus: \"done\"\nsystem: \"Factory\"\n---\n## Why\n\nFrom the sweep report f9bc (issues/.outputs/files/product/o-20261117-f9bc-report.md), item 2: its Why and Evidence lines are the brief.\n"
	twinReport = "factory/memory-usefulness-a-first-look"
	// The slugs come from the titles.
	twinScoredSlug = "factory/memory-usefulness-is-scored-only-at-statuses-where-a-lift-is-possible-not-20-no-help-stages-at-idea"
	twinMixSlug    = "factory/memory-show-and-the-unhelpful-list-show-the-status-mix-so-an-empty-score-is-visible-before-anyone-forgets-a-memory"
)

func twinProject(t *testing.T) (*Context, *bytes.Buffer, string) {
	t.Helper()
	proj := newTestProject(t)
	for _, d := range []string{"Factory", ".outputs"} {
		if err := os.MkdirAll(filepath.Join(proj.IssueDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(proj.IssueDir, "Factory", "memory-scored-at-lift-statuses.md"), twinScored)
	mustWrite(t, filepath.Join(proj.IssueDir, "Factory", "memory-show-status-mix.md"), twinMix)
	mustWrite(t, filepath.Join(proj.IssueDir, ".outputs", "outputs.jsonl"),
		fmt.Sprintf(`{"op":"add","id":"o-20261117-f9bc","date":"2026-11-17T17:09:32Z","department":"product","title":"Memory usefulness","kind":"report","file":"product/o-20261117-f9bc-report.md","issue":%q}`+"\n", twinReport))
	ctx, out, _ := testContext(proj)
	return ctx, out, proj.IssueDir
}

// TestCreateWarnsOnDoneTwinFromTheSameSweepItem: 445 named the report
// issue, not the output, and its follow-up number, not an item; create
// maps the slug to the output and warns with the done issue and the close
// line. It still writes the issue.
func TestCreateWarnsOnDoneTwinFromTheSameSweepItem(t *testing.T) {
	ctx, out, dir := twinProject(t)
	body := "Follow-up from the report " + twinReport + " (its code follow-up 2; see the report on the shelf)."
	if err := runCreate(ctx, []string{"--title", "Status mix for scored uses", "--system", "CLI", "--body", body}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"⚠ A done issue may already hold this",
		"- " + twinMixSlug + ": same sweep source (report f9bc, item 2)",
		"If it does: issue-cli close cli/status-mix-for-scored-uses --fixed-by " + twinMixSlug,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("create output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, twinScoredSlug) {
		t.Errorf("item 1 named for an item-2 follow-up:\n%s", got)
	}
	readIssueFile(t, filepath.Join(dir, "CLI", "status-mix-for-scored-uses.md"))
}

// TestCreateWarnsOnDoneTwinByTitle: 444's title shares 7 of its 12 words
// with the done issue, with no source line at all.
func TestCreateWarnsOnDoneTwinByTitle(t *testing.T) {
	ctx, out, _ := twinProject(t)
	title := "Memory usefulness is scored only where a memory could have helped (a lift is possible), not on every briefing that carried it"
	if err := runCreate(ctx, []string{"--title", title, "--system", "Factory"}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "- "+twinScoredSlug+": 7 of 12 title words") {
		t.Errorf("no title twin:\n%s", got)
	}
}

// TestCreateQuietWithoutDoneTwin: another topic, the same source's other
// item and an open twin warn nothing.
func TestCreateQuietWithoutDoneTwin(t *testing.T) {
	ctx, out, dir := twinProject(t)
	mustWrite(t, filepath.Join(dir, "open-twin.md"), "---\ntitle: \"Board cards get a colour for each department, in the board view\"\nstatus: \"idea\"\n---\nFrom the sweep report f9bc, item 3.\n")
	body := "From the sweep report f9bc (o-20261117-f9bc), item 3: the brief."
	if err := runCreate(ctx, []string{"--title", "Board cards get a colour per department", "--body", body}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Contains(got, "done issue") {
		t.Errorf("warned without a done twin:\n%s", got)
	}
}

func TestTwinSource(t *testing.T) {
	hexes := map[string]string{twinReport: "f9bc"}
	for _, c := range []struct{ body, want string }{
		{"From retro sweep o-20261120-3387 (report.md), item N4 (cause C5)", "3387#N4"},
		{"From the sweep report F9BC, item 1:", "f9bc#1"},
		{"Follow-up from the report " + twinReport + " (its code follow-up 1)", "f9bc#1"},
		{"Follow-up from the report factory/unknown (its code follow-up 1)", ""},
		{"From sweep o-20261105-665d with no item", ""},
		{"item 4 of nothing", ""},
		{"Found by factory/experiment-x (## Chore, finding 3); it blocks", "factory/experiment-x#3"},
		{"From factory/experiment-x, ## Chore, finding 3:", "factory/experiment-x#3"},
		{"Found by " + twinReport + " (finding 2)", "f9bc#2"},
		{strings.Repeat("x", twinHead) + " o-20261105-665d item 1", ""},
	} {
		if got := twinSource(c.body, hexes); got != c.want {
			t.Errorf("twinSource(%.60q) = %q, want %q", c.body, got, c.want)
		}
	}
}

func TestWarnDoneTwinsCapsTheList(t *testing.T) {
	var twins []doneTwin
	for i := range 5 {
		twins = append(twins, doneTwin{Slug: fmt.Sprintf("x/done-%d", i), Shared: 6, Of: 8})
	}
	var b bytes.Buffer
	warnDoneTwins(&b, "x/new", twins)
	got := b.String()
	if !strings.Contains(got, "x/done-2: 6 of 8 title words") || strings.Contains(got, "x/done-3") || !strings.Contains(got, "… and 2 more") {
		t.Errorf("list not capped at %d:\n%s", twinMaxShown, got)
	}
	b.Reset()
	warnDoneTwins(&b, "x/new", nil)
	if b.Len() != 0 {
		t.Errorf("no twins printed %q", b.String())
	}
}

// The bench-run-restarts pair (sweep o-20261129-45bd, P3): the done
// original from a source issue's finding, and its open and parked
// re-filings.
const (
	twinFresh     = "---\ntitle: \"bench run restarts a worker at a session: fresh status, so a fresh variant is scored as fresh work, not as a stop\"\nstatus: \"done\"\nsystem: \"Factory\"\n---\n## Why\n\nFrom factory/experiment-continue-against-fresh-per-stage-on-the-golden-set, ## Chore, finding 3: bench run starts one worker per task.\n"
	twinFreshSlug = "factory/bench-run-restarts-a-worker-at-a-session-fresh-status-so-a-fresh-variant-is-scored-as-fresh-work-not-as-a-stop"
	twinFinding   = "Part of the epic. Found by factory/experiment-continue-against-fresh-per-stage-on-the-golden-set (## Chore, finding 4); it blocks the experiment."
)

// TestCreateWarnsOnDoneTwinByTitlePrefix: three words, too few to share
// five, but the start of the done issue's title.
func TestCreateWarnsOnDoneTwinByTitlePrefix(t *testing.T) {
	ctx, out, dir := twinProject(t)
	mustWrite(t, filepath.Join(dir, "Factory", "bench-fresh.md"), twinFresh)
	if err := runCreate(ctx, []string{"--title", "Bench run restarts", "--system", "Factory"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"- " + twinFreshSlug + ": one title starts the other (3 words)",
		"If it does: issue-cli close factory/bench-run-restarts --fixed-by " + twinFreshSlug,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("create output lacks %q:\n%s", want, got)
		}
	}
}

// TestCreateWarnsOnTwinFromTheSameFinding: a brief naming another issue's
// finding matches a done issue from that finding, and an open child filed
// for it; a parked duplicate and another finding don't.
func TestCreateWarnsOnTwinFromTheSameFinding(t *testing.T) {
	ctx, out, dir := twinProject(t)
	src := "factory/experiment-continue-against-fresh-per-stage-on-the-golden-set"
	mustWrite(t, filepath.Join(dir, "Factory", "bench-fresh.md"), strings.Replace(twinFresh, "finding 3", "finding 4", 1))
	mustWrite(t, filepath.Join(dir, "Factory", "open-child.md"), "---\ntitle: \"Score a fresh variant\"\nstatus: \"in progress\"\nsystem: \"Factory\"\n---\nFrom "+src+", finding 4.\n")
	mustWrite(t, filepath.Join(dir, "Factory", "parked-dup.md"), "---\ntitle: \"Fresh variant again\"\nstatus: \"parked\"\nsystem: \"Factory\"\n---\nFound by "+src+" (finding 4).\n")
	mustWrite(t, filepath.Join(dir, "Factory", "other-finding.md"), "---\ntitle: \"Golden set grows\"\nstatus: \"idea\"\nsystem: \"Factory\"\n---\nFrom "+src+", finding 2.\n")
	if err := runCreate(ctx, []string{"--title", "Fresh variants score as work", "--system", "Factory", "--body", twinFinding}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"⚠ A done issue may already hold this",
		"- " + twinFreshSlug + ": same source (" + src + ", finding 4)",
		"⚠ An open issue was already filed from the same source:",
		"- factory/score-a-fresh-variant: in progress, same source (" + src + ", finding 4)",
		"If it is the same work: issue-cli close factory/fresh-variants-score-as-work --duplicate-of factory/score-a-fresh-variant",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("create output lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"fresh-variant-again", "golden-set-grows"} {
		if strings.Contains(got, not) {
			t.Errorf("%s named:\n%s", not, got)
		}
	}
}

func TestTitlePrefix(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Bench run restarts", "bench run restarts a worker at a fresh status", true},
		{"bench run restarts a worker at a fresh status", "Bench run restarts", true},
		{"Bench run", "bench run restarts a worker", false},
		{"Bench restarts run", "bench run restarts a worker", false},
	} {
		if got := titlePrefix(memory.Words(c.a), memory.Words(c.b)); got != c.want {
			t.Errorf("titlePrefix(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
