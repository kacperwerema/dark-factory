package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/outputs"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// queueCLIProject is outputsProject with Marketing on the owner's release
// schedule: 1 or 2 a day, at most 10 a week, at 09:00.
func queueCLIProject(t *testing.T) *tracker.Project {
	t.Helper()
	proj := outputsProject(t)
	proj.Departments[0].Release = &tracker.ReleaseSchedule{PerDay: "1-2", PerWeek: 10, At: "09:00"}
	return proj
}

// approvedOutput adds a Marketing post with link and approves it.
func approvedOutput(t *testing.T, proj *tracker.Project, title, link string) *outputs.Output {
	t.Helper()
	o := addOutput(t, proj, "--issue", "seo-pass", "--title", title, "--kind", "post", "--url", link)
	ctx, _ := goalsCtx(t, proj, false)
	if err := runOutput(ctx, []string{"review", shortID(o.ID), "approve", "--quote", "ok"}); err != nil {
		t.Fatal(err)
	}
	return o
}

func runOut(t *testing.T, proj *tracker.Project, now time.Time, args ...string) (string, error) {
	t.Helper()
	ctx, out, errOut := newTestContext(proj, false)
	ctx.Now = func() time.Time { return now }
	err := runOutput(ctx, args)
	return out.String() + errOut.String(), err
}

// TestOutputQueueCLI: queue takes the next slot and prints what to do with
// the date; --queued lists it; --at and unqueue; publish refuses on a
// scheduled department and --now goes past it (AC1, AC2, AC6).
func TestOutputQueueCLI(t *testing.T) {
	asLead(t)
	proj := queueCLIProject(t)
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.Local)
	slot := time.Date(2026, 10, 30, 9, 0, 0, 0, time.Local).Format(time.RFC3339)
	a := approvedOutput(t, proj, "First", "https://acme.example/blog/first")
	b := approvedOutput(t, proj, "Second", "https://acme.example/blog/second")

	s, err := runOut(t, proj, now, "publish", shortID(a.ID))
	if err == nil || !strings.Contains(err.Error(), "releases on a schedule (1-2 a day, at most 10 a week, at 09:00)") || !strings.Contains(err.Error(), "output queue "+shortID(a.ID)) || !strings.Contains(err.Error(), "--now") {
		t.Fatalf("publish on a scheduled department: %v\n%s", err, s)
	}
	s, err = runOut(t, proj, now, "queue", shortID(a.ID))
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, s, "✓ Queued "+shortID(a.ID)+" for Fri 2026-10-30 09:00: First (Marketing: 1-2 a day, at most 10 a week, at 09:00)")
	assertContains(t, s, "[queued] post · First")
	assertContains(t, s, "publishAt: "+slot)
	assertContains(t, s, "cms-ghost.sh publish --file <it> --title \"<title>\" --kind post --at "+slot)
	assertContains(t, s, "output release")

	s, err = runOut(t, proj, now, "queue", shortID(b.ID), "--at", "2026-11-03")
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, s, "for Tue 2026-11-03 09:00")
	if _, err := runOut(t, proj, now, "queue", shortID(b.ID), "--at", "2026-10-01"); err == nil || !strings.Contains(err.Error(), "is past") {
		t.Errorf("--at in the past: %v", err)
	}
	if _, err := runOut(t, proj, now, "queue", shortID(b.ID), "--at", "tomorrow"); err == nil || !strings.Contains(err.Error(), "YYYY-MM-DD") {
		t.Errorf("--at unparsed: %v", err)
	}

	ctx, out := goalsCtx(t, proj, false)
	if err := runOutputs(ctx, []string{"--queued"}); err != nil {
		t.Fatal(err)
	}
	q := out.String()
	assertContains(t, q, "== Marketing · 2 queued · 1-2 a day, at most 10 a week, at 09:00 ==")
	if strings.Index(q, "First") > strings.Index(q, "Second") {
		t.Errorf("--queued is soonest first:\n%s", q)
	}
	assertContains(t, q, "🗓 ")

	s, err = runOut(t, proj, now, "unqueue", shortID(b.ID))
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, s, "✓ Out of the queue, approved again")
	s, err = runOut(t, proj, now, "publish", shortID(b.ID), "--now")
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, s, "✓ Published")
	assertContains(t, s, "warning: Marketing releases on a schedule")

	// A kind the schedule doesn't pace (a report) publishes at once.
	r := addOutput(t, proj, "--issue", "seo-pass", "--title", "Brand", "--kind", "report", "--url", "https://acme.example/brand")
	if _, err := runOut(t, proj, now, "review", shortID(r.ID), "approve", "--quote", "ok"); err != nil {
		t.Fatal(err)
	}
	if s, err := runOut(t, proj, now, "publish", shortID(r.ID)); err != nil || strings.Contains(s, "warning") {
		t.Errorf("a report on a scheduled department: %v\n%s", err, s)
	}

	// No schedule: publish as before, queue wants --at.
	proj.Departments[0].Release = nil
	c := approvedOutput(t, proj, "Third", "https://acme.example/blog/third")
	if _, err := runOut(t, proj, now, "queue", shortID(c.ID)); err == nil || !strings.Contains(err.Error(), "--at") {
		t.Errorf("queue without a schedule: %v", err)
	}
	if s, err := runOut(t, proj, now, "publish", shortID(c.ID)); err != nil || strings.Contains(s, "warning") {
		t.Errorf("publish without a schedule: %v\n%s", err, s)
	}
}

// TestOutputReleaseCLI: release marks what is due and live published,
// holds what isn't, and a second run changes nothing; the check-in
// commands carry the hint while something is due (AC4, AC5).
func TestOutputReleaseCLI(t *testing.T) {
	asLead(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/late") {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	proj := queueCLIProject(t)
	before := time.Date(2026, 10, 29, 12, 0, 0, 0, time.Local)
	live := approvedOutput(t, proj, "Live", srv.URL+"/live")
	late := approvedOutput(t, proj, "Late", srv.URL+"/late")
	for _, o := range []*outputs.Output{live, late} {
		if _, err := runOut(t, proj, before, "queue", shortID(o.ID), "--at", "2026-10-30T09:00"); err != nil {
			t.Fatal(err)
		}
	}
	if line := releaseDueLine(proj, before); line != "" {
		t.Errorf("nothing due yet: %q", line)
	}
	after := time.Date(2026, 10, 30, 10, 0, 0, 0, time.Local)
	if line := releaseDueLine(proj, after); !strings.Contains(line, "⚠ 2 queued outputs are due for release (marketing 2): issue-cli --project acme output release") {
		t.Errorf("due line = %q", line)
	}
	s, err := runOut(t, proj, after, "release", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, s, "Would release (dry run) 1")
	s, err = runOut(t, proj, after, "release")
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, s, "✓ Released 1:")
	assertContains(t, s, "Live · "+srv.URL+"/live")
	assertContains(t, s, "⚠ Held 1 (still queued):")
	assertContains(t, s, "not live yet: 404 Not Found")

	list, _ := outputs.Load(proj)
	got, _ := outputs.Find(list, live.ID)
	if got.State != outputs.StatePublished || !got.Published.Equal(time.Date(2026, 10, 30, 9, 0, 0, 0, time.Local)) {
		t.Errorf("released = %s at %s", got.State, got.Published)
	}
	ctx, out, _ := newTestContext(proj, true)
	ctx.Now = func() time.Time { return after }
	if err := runOutput(ctx, []string{"release"}); err != nil {
		t.Fatal(err)
	}
	var r releaseResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Released) != 0 || len(r.Held) != 1 {
		t.Errorf("second run: %+v", r)
	}
	s, _ = runOut(t, proj, after, "release", "--no-verify")
	assertContains(t, s, "✓ Released 1:")
	s, _ = runOut(t, proj, after, "release")
	assertContains(t, s, "Nothing due for release: the queue is empty.")
}

// TestCheckInReleases: job due and queue next print the release hint, and
// the lead's tick runs the release itself, saying a held one once (AC5).
func TestCheckInReleases(t *testing.T) {
	asLead(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/late") {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	proj := queueCLIProject(t)
	before := time.Date(2026, 10, 29, 12, 0, 0, 0, time.Local)
	after := time.Date(2026, 10, 30, 10, 0, 0, 0, time.Local)
	live := approvedOutput(t, proj, "Live", srv.URL+"/live")
	late := approvedOutput(t, proj, "Late", srv.URL+"/late")
	for _, o := range []*outputs.Output{live, late} {
		if _, err := runOut(t, proj, before, "queue", shortID(o.ID), "--at", "2026-10-30T09:00"); err != nil {
			t.Fatal(err)
		}
	}
	ctx, out, _ := newTestContext(proj, false)
	ctx.Now = func() time.Time { return after }
	if err := runJobDue(ctx, nil); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "⚠ 2 queued outputs are due for release (marketing 2)")
	ctx, out, _ = newTestContext(proj, false)
	ctx.Now = func() time.Time { return after }
	printReleaseDue(ctx)
	assertContains(t, out.String(), "output release")

	var w strings.Builder
	tick := &leadTicker{w: &w, seen: map[string]time.Time{}, now: after}
	leadTickRelease(ctx, tick)
	s := w.String()
	assertContains(t, s, "release: 1 queued output(s) published on their date: "+shortID(live.ID)+" Live")
	assertContains(t, s, "release: "+shortID(late.ID)+" Late held: "+srv.URL+"/late not live yet: 404 Not Found")
	if tick.count().news != 1 {
		t.Errorf("news = %d, want 1 (the held one; a release is no news)", tick.count().news)
	}
	// The next tick: the held one is said once; nothing else is due.
	w.Reset()
	next := &leadTicker{w: &w, seen: map[string]time.Time{}, now: after.Add(time.Minute), prev: leadTickState{Said: tick.seen}}
	leadTickRelease(ctx, next)
	if w.Len() != 0 {
		t.Errorf("second tick said:\n%s", w.String())
	}
}

// TestMarketingPublishQueues: the bundled marketing template's publish
// steps (content, piece, seo-pass) queue a new post when the department
// paces its posts, naming the date's two homes (AC7).
func TestMarketingPublishQueues(t *testing.T) {
	wf := loadMarketingWorkflow(t)
	for _, typ := range []string{"piece", "seo-pass"} {
		assertPromptSays(t, typ, "publish", effectivePrompts(t, wf, typ)["publish"],
			"`Release:` line", "issue-cli output queue <id> --url <its link once live>", "`publishAt`", "--at <that time>", "the lead's check-in marks it published on the day")
	}
	var content string
	for _, s := range wf.Statuses {
		if s.Name == "publish" {
			content = s.Prompt
		}
	}
	assertPromptSays(t, "content", "publish", content, "issue-cli output queue <id>", "docs/patterns/site-publish-queue.md", "`issue-cli output release`")
}

// TestDepartmentShowRelease: department show prints the schedule, the
// queue and the next free slot.
func TestDepartmentShowRelease(t *testing.T) {
	asLead(t)
	proj := queueCLIProject(t)
	var b strings.Builder
	printReleaseLine(&b, proj, "marketing", time.Date(2026, 10, 29, 12, 0, 0, 0, time.Local))
	assertContains(t, b.String(), "Release: 1-2 a day, at most 10 a week, at 09:00 · 0 queued · next free Fri 2026-10-30 09:00 (issue-cli --project acme outputs --queued)")
	proj.Departments[0].Release = &tracker.ReleaseSchedule{At: "09:00", Budgets: []tracker.ReleaseBudget{
		{Kinds: []string{"post"}, PerDay: "1"}, {Kinds: []string{"page"}, PerDay: "1-2"},
	}}
	post := approvedOutput(t, proj, "Post", "https://acme.example/blog/post")
	if _, err := runOut(t, proj, time.Date(2026, 10, 29, 12, 0, 0, 0, time.Local), "queue", shortID(post.ID)); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	printReleaseLine(&b, proj, "marketing", time.Date(2026, 10, 29, 12, 0, 0, 0, time.Local))
	assertContains(t, b.String(), "Release: post 1 a day · page 1-2 a day · at 09:00 · 1 queued · next free post Sat 2026-10-31 09:00, page Fri 2026-10-30 09:00 (")
	proj.Departments[0].Release = &tracker.ReleaseSchedule{PerDay: "x"}
	b.Reset()
	printReleaseLine(&b, proj, "marketing", time.Now())
	assertContains(t, b.String(), "Release: ! release: per_day")
}
