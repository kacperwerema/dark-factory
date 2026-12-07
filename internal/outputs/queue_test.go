package outputs

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// owlSchedule is the owner's numbers: 1 or 2 a day, at most 10 a week.
func owlSchedule() *tracker.ReleaseSchedule {
	return &tracker.ReleaseSchedule{PerDay: "1-2", PerWeek: 10, At: "09:00"}
}

// queueProject has Marketing on the owner's schedule.
func queueProject(t *testing.T) *tracker.Project {
	t.Helper()
	p := project(t)
	p.Name = "Acme"
	p.Departments[0].Release = owlSchedule()
	return p
}

// approved adds n approved outputs to Marketing, each with a URL.
func approved(t *testing.T, p *tracker.Project, n int) []*Output {
	t.Helper()
	var out []*Output
	for i := 0; i < n; i++ {
		o, err := Add(p, AddInput{Department: "marketing", Title: fmt.Sprintf("Post %d", i), Kind: "post", URL: fmt.Sprintf("https://acme.example/blog/p%d", i), Issue: "content/p"}, now)
		if err != nil {
			t.Fatal(err)
		}
		if o, err = Review(p, o.ID, StateApproved, "ok", "on the shelf", "owner", now); err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
	return out
}

func TestParseSchedule(t *testing.T) {
	s, err := ParseSchedule(owlSchedule(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Budgets) != 1 || s.Budgets[0].Min != 1 || s.Budgets[0].Max != 2 || s.Budgets[0].Week != 10 || s.Hour != 9 || len(s.Days) != 7 {
		t.Errorf("schedule = %+v", s)
	}
	if got := s.String(); got != "1-2 a day, at most 10 a week, at 09:00" {
		t.Errorf("String = %q", got)
	}
	for _, bad := range []tracker.ReleaseSchedule{
		{}, {PerDay: "two"}, {PerDay: "2-1"}, {PerDay: "0"}, {PerDay: "1", At: "9am"}, {PerDay: "1", Days: []string{"monday"}}, {PerDay: "1", PerWeek: -1},
	} {
		if _, err := ParseSchedule(&bad, "x"); err == nil || !strings.Contains(err.Error(), "release:") {
			t.Errorf("%+v: err = %v, want a release: error", bad, err)
		}
	}
	s, err = ParseSchedule(&tracker.ReleaseSchedule{PerDay: "1", Days: []string{"Mon", "wed"}}, "x")
	if err != nil {
		t.Fatal(err)
	}
	if s.Paces("report") || !s.Paces("Post") {
		t.Errorf("kinds = %v: want post alone by default", s.Budgets[0].Kinds)
	}
	if !strings.HasSuffix(s.String(), "on mon, wed") || s.Capacity("post", time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) != 0 {
		t.Errorf("days: %q, Tuesday capacity %d", s.String(), s.Capacity("post", time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)))
	}
}

// TestQueuePacesBySchedule queues 30 approved outputs with no --at: every
// release day gets 1 or 2, no ISO week more than 10, all at 09:00, and a
// second project over the same log draws the same days (AC1).
func TestQueuePacesBySchedule(t *testing.T) {
	plan := func() []time.Time {
		p := queueProject(t)
		var at []time.Time
		for _, o := range approved(t, p, 30) {
			q, err := Queue(p, o.ID, time.Time{}, "", "agent", now)
			if err != nil {
				t.Fatal(err)
			}
			if q.State != StateQueued || q.Planned.IsZero() {
				t.Fatalf("queued = %+v", q)
			}
			at = append(at, q.Planned)
		}
		return at
	}
	first, second := plan(), plan()
	days, weeks := map[string]int{}, map[string]int{}
	for i, at := range first {
		if !at.Equal(second[i]) {
			t.Errorf("slot %d: %s then %s: the draw must be the same on every call", i, at, second[i])
		}
		if !at.After(now) || at.Hour() != 9 || at.Minute() != 0 {
			t.Errorf("slot %d at %s: want 09:00 after now", i, at)
		}
		days[dayKey(at)]++
		weeks[weekKey(at)]++
	}
	// Days from the first to the last slot: each 1 or 2, unless its week is full.
	start := time.Date(first[0].Year(), first[0].Month(), first[0].Day(), 0, 0, 0, 0, first[0].Location())
	last := first[len(first)-1]
	for d := start; !d.After(last); d = d.AddDate(0, 0, 1) {
		n := days[dayKey(d)]
		if n > 2 || (n == 0 && weeks[weekKey(d)] < 10) {
			t.Errorf("%s has %d (week %s has %d)", dayKey(d), n, weekKey(d), weeks[weekKey(d)])
		}
	}
	twos := 0
	for _, n := range days {
		if n == 2 {
			twos++
		}
	}
	if twos == 0 || twos == len(days) {
		t.Errorf("days = %v: want a mix of 1 and 2", days)
	}
	for w, n := range weeks {
		if n > 10 {
			t.Errorf("week %s has %d, cap 10", w, n)
		}
	}
}

func TestQueueAtUnqueueAndRefusals(t *testing.T) {
	p := queueProject(t)
	list := approved(t, p, 2)
	a, b := list[0], list[1]
	at := time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)
	q, err := Queue(p, a.ID, at, "https://acme.example/blog/new", "agent", now)
	if err != nil {
		t.Fatal(err)
	}
	if !q.Planned.Equal(at) || q.URL != "https://acme.example/blog/new" {
		t.Errorf("queued = %+v", q)
	}
	// Again without --at keeps the date.
	if q, err = Queue(p, a.ID, time.Time{}, "", "agent", now); err != nil || !q.Planned.Equal(at) {
		t.Errorf("requeue: %+v, %v", q, err)
	}
	if q, err = Unqueue(p, a.ID, "agent", now); err != nil || q.State != StateApproved || !q.Planned.IsZero() {
		t.Errorf("unqueue: %+v, %v", q, err)
	}
	if _, err := Unqueue(p, a.ID, "agent", now); err == nil {
		t.Error("unqueue of an approved output went through")
	}
	// Review, rejected and published refuse.
	r, _ := Add(p, AddInput{Department: "marketing", Title: "Draft", Kind: "post", URL: "https://acme.example/d"}, now)
	if _, err := Queue(p, r.ID, at, "", "agent", now); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Errorf("review: %v", err)
	}
	if _, err := Review(p, r.ID, StateRejected, "no", "on the shelf", "owner", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Queue(p, r.ID, at, "", "agent", now); err == nil {
		t.Error("a rejected output was queued")
	}
	if _, err := Publish(p, b.ID, "", "agent", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Queue(p, b.ID, at, "", "agent", now); err == nil {
		t.Error("a published output was queued")
	}
	// No schedule: --at needed.
	p.Departments[0].Release = nil
	if _, err := Queue(p, a.ID, time.Time{}, "", "agent", now); err == nil || !strings.Contains(err.Error(), "--at") {
		t.Errorf("no schedule: %v", err)
	}
	if q, err := Queue(p, a.ID, at, "", "agent", now); err != nil || q.State != StateQueued {
		t.Errorf("no schedule with --at: %+v, %v", q, err)
	}
	// A rejection or a revise drops the slot.
	if q, err := Review(p, a.ID, StateRejected, "pull it", "on the shelf", "owner", now); err != nil || !q.Planned.IsZero() {
		t.Errorf("reject of a queued output: %+v, %v", q, err)
	}
}

// TestReleaseMarksDuePublished: due outputs get a publish line dated their
// planned time with their URL; one whose URL isn't live, or with no URL,
// stays queued and is named; a second run changes nothing (AC4).
func TestReleaseMarksDuePublished(t *testing.T) {
	p := queueProject(t)
	list := approved(t, p, 4)
	day := now.Add(-24 * time.Hour)
	for i, o := range list[:3] {
		if _, err := Queue(p, o.ID, day.Add(time.Duration(i)*time.Hour), "", "agent", now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Queue(p, list[3].ID, now.Add(48*time.Hour), "", "agent", now); err != nil { // not due
		t.Fatal(err)
	}
	dead := list[1].URL
	verify := func(u string) error {
		if u == dead {
			return errors.New("404 Not Found")
		}
		return nil
	}
	if got := DueByDepartment(mustLoad(t, p), now)["marketing"]; got != 3 {
		t.Errorf("due = %d, want 3", got)
	}
	// A dry run writes nothing.
	if rel, _, err := Release(p, "", verify, "release", now, true); err != nil || len(rel) != 2 {
		t.Fatalf("dry: %d, %v", len(rel), err)
	}
	if got := len(Due(mustLoad(t, p), now)); got != 3 {
		t.Fatalf("dry run changed the log: %d due", got)
	}
	rel, held, err := Release(p, "", verify, "release", now, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel) != 2 || len(held) != 1 || held[0].Output.ID != list[1].ID || !strings.Contains(held[0].Why, "404") {
		t.Fatalf("released %d, held %+v", len(rel), held)
	}
	for _, o := range rel {
		if o.State != StatePublished || !o.Published.Equal(o.Planned) || o.URL == "" {
			t.Errorf("released = %+v", o)
		}
	}
	again, held2, _ := Release(p, "", verify, "release", now, false)
	if len(again) != 0 || len(held2) != 1 {
		t.Errorf("second run released %d, held %d", len(again), len(held2))
	}
	// The future one is untouched; its slot still counts.
	o, _ := Find(mustLoad(t, p), list[3].ID)
	if o.State != StateQueued {
		t.Errorf("future output = %s", o.State)
	}
}

func TestReleaseHoldsAnOutputWithNoURL(t *testing.T) {
	p := queueProject(t)
	writeFile(t, p.WorkDir+"/post.md", "# post")
	o, err := Add(p, AddInput{Department: "marketing", Title: "Post", Kind: "post", Path: "post.md"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Review(p, o.ID, StateApproved, "ok", "on the shelf", "owner", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Queue(p, o.ID, now.Add(-time.Hour), "", "agent", now); err != nil {
		t.Fatal(err)
	}
	_, held, err := Release(p, "", nil, "release", now, false)
	if err != nil || len(held) != 1 || !strings.Contains(held[0].Why, "--url") {
		t.Errorf("held = %+v, %v", held, err)
	}
}

func mustLoad(t *testing.T, p *tracker.Project) []*Output {
	t.Helper()
	list, _ := Load(p)
	return list
}

// splitSchedule is the owner's numbers for a site: a blog post a day, and
// 1-2 other site changes (pages) a day, each budget on its own.
func splitSchedule() *tracker.ReleaseSchedule {
	return &tracker.ReleaseSchedule{At: "09:00", Budgets: []tracker.ReleaseBudget{
		{Kinds: []string{"post"}, PerDay: "1"},
		{Kinds: []string{"Page", "landing"}, PerDay: "1-2", PerWeek: 8},
	}}
}

func TestParseScheduleBudgets(t *testing.T) {
	s, err := ParseSchedule(splitSchedule(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Budgets) != 2 || s.Budget("post") != s.Budgets[0] || s.Budget("PAGE") != s.Budgets[1] || s.Budget("landing") != s.Budgets[1] || s.Paces("report") {
		t.Errorf("budgets = %+v %+v", s.Budgets[0], s.Budgets[1])
	}
	if got := s.String(); got != "post 1 a day · page, landing 1-2 a day, at most 8 a week · at 09:00" {
		t.Errorf("String = %q", got)
	}
	for _, c := range []struct {
		r    tracker.ReleaseSchedule
		want string
	}{
		{tracker.ReleaseSchedule{PerDay: "1", Budgets: []tracker.ReleaseBudget{{Kinds: []string{"post"}, PerDay: "1"}}}, "write one form"},
		{tracker.ReleaseSchedule{Kinds: []string{"post"}, Budgets: []tracker.ReleaseBudget{{Kinds: []string{"post"}, PerDay: "1"}}}, "write one form"},
		{tracker.ReleaseSchedule{Budgets: []tracker.ReleaseBudget{{PerDay: "1"}}}, "budgets[1]: kinds is missing"},
		{tracker.ReleaseSchedule{Budgets: []tracker.ReleaseBudget{{Kinds: []string{"post"}, PerDay: "1"}, {Kinds: []string{"POST"}, PerDay: "2"}}}, `budgets[2]: kind "post" is in budgets[1] too`},
		{tracker.ReleaseSchedule{Budgets: []tracker.ReleaseBudget{{Kinds: []string{"post"}, PerDay: "1"}, {Kinds: []string{"page"}, PerDay: "2-1"}}}, `release: budgets[2]: per_day "2-1"`},
		{tracker.ReleaseSchedule{Budgets: []tracker.ReleaseBudget{{Kinds: []string{"page"}, PerDay: "1", PerWeek: -2}}}, "budgets[1]: per_week -2"},
		{tracker.ReleaseSchedule{Budgets: []tracker.ReleaseBudget{{Kinds: []string{"page"}}}}, "budgets[1]: per_day is missing"},
	} {
		if _, err := ParseSchedule(&c.r, "x"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want %q", c.r, err, c.want)
		}
	}
}

// TestSingleFormDrawsAsBefore: a schedule written before budgets: draws its
// day counts from sha256(project/dept|date) as it always did, so its queued
// days keep their meaning; a kind it doesn't pace still gets a slot.
func TestSingleFormDrawsAsBefore(t *testing.T) {
	s, err := ParseSchedule(owlSchedule(), "Acme/marketing")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		d := time.Date(2026, 12, 1+i, 0, 0, 0, 0, time.UTC)
		sum := sha256.Sum256([]byte("Acme/marketing|" + d.Format("2006-01-02")))
		want := 1 + int(binary.BigEndian.Uint32(sum[:4])%2)
		if got := s.Capacity("post", d); got != want {
			t.Errorf("%s: capacity %d, want %d (the draw before budgets:)", d.Format("2006-01-02"), got, want)
		}
	}
	if _, err := s.NextSlot("report", nil, nil, now); err != nil {
		t.Errorf("single form, an unpaced kind: %v", err)
	}
	split, _ := ParseSchedule(splitSchedule(), "Acme/marketing")
	if _, err := split.NextSlot("report", nil, nil, now); err == nil || !strings.Contains(err.Error(), "--at") {
		t.Errorf("budgets, an unpaced kind: %v", err)
	}
}

// TestQueueBudgetsPaceEachKindApart queues 10 posts and 10 pages with no
// --at under budgets: every day takes at most 1 post and at most 2 pages,
// the posts fill one a day from the first slot whatever the pages took,
// and the pages keep their own week cap of 8.
func TestQueueBudgetsPaceEachKindApart(t *testing.T) {
	p := project(t)
	p.Name = "Acme"
	p.Departments[0].Release = splitSchedule()
	var ids []string
	for i := 0; i < 10; i++ {
		for _, kind := range []string{"page", "post"} {
			o, err := Add(p, AddInput{Department: "marketing", Title: fmt.Sprintf("%s %d", kind, i), Kind: kind, URL: fmt.Sprintf("https://acme.example/%s/%d", kind, i)}, now)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = Review(p, o.ID, StateApproved, "ok", "on the shelf", "owner", now); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, o.ID)
		}
	}
	posts, pages, pageWeeks := map[string]int{}, map[string]int{}, map[string]int{}
	var postDays []time.Time
	for _, id := range ids {
		q, err := Queue(p, id, time.Time{}, "", "agent", now)
		if err != nil {
			t.Fatal(err)
		}
		if q.Kind == "post" {
			posts[dayKey(q.Planned)]++
			postDays = append(postDays, q.Planned)
		} else {
			pages[dayKey(q.Planned)]++
			pageWeeks[weekKey(q.Planned)]++
		}
	}
	first := time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)
	for i, at := range postDays {
		if want := first.AddDate(0, 0, i); !at.Equal(want) {
			t.Errorf("post %d at %s, want %s: one a day, pages take none of its slots", i, at, want)
		}
	}
	for d, n := range posts {
		if n > 1 {
			t.Errorf("%s has %d posts, budget 1", d, n)
		}
	}
	twos := 0
	for d, n := range pages {
		if n > 2 {
			t.Errorf("%s has %d pages, budget 1-2", d, n)
		}
		if n == 2 {
			twos++
		}
	}
	if twos == 0 {
		t.Errorf("pages = %v: want some days with 2", pages)
	}
	for w, n := range pageWeeks {
		if n > 8 {
			t.Errorf("week %s has %d pages, cap 8", w, n)
		}
	}
	if pages[dayKey(first)] == 0 {
		t.Errorf("no page on %s: a post on that day must not take a page's slot", dayKey(first))
	}
}
