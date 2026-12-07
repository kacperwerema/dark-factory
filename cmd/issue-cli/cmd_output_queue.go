package main

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/outputs"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The publishing queue: output queue, unqueue and release, and the refusal
// output publish gives on a department with a release: schedule. See
// docs/departments.md#publishing-queue.

// releaseVerifyTimeout bounds release's GET of one URL.
const releaseVerifyTimeout = 5 * time.Second

const outputQueueUsage = "usage: issue-cli output queue <id> [--at YYYY-MM-DD[THH:MM]] [--url <its link once live>]"

func runOutputQueue(ctx *Context, args []string) error {
	fs := newFlagSet("output queue", ctx)
	atFlag := fs.String("at", "", "the planned release, YYYY-MM-DD (at the schedule's time) or YYYY-MM-DDTHH:MM, local; default the next free slot")
	link := fs.String("url", "", "the link it will have once live (http/https)")
	if err := parseFlagsArgs(ctx, fs, args, exactArgs(1, &usageError{msg: outputQueueUsage})); err != nil {
		return err
	}
	p := ctx.Project
	now := ctx.now()
	list, _ := outputs.Load(p)
	target, err := outputs.Find(list, fs.Arg(0))
	if err != nil {
		return err
	}
	sched, serr := outputs.ScheduleFor(p, target.Department)
	at, err := parseQueueAt(*atFlag, sched, now)
	if err != nil {
		return err
	}
	if serr != nil && at.IsZero() {
		return fmt.Errorf("%s's release: in projects.yaml: %w", target.Name, serr)
	}
	issues, _ := tracker.LoadIssues(p.IssueDir)
	o, err := outputs.Queue(p, target.ID, at, *link, whoAmI(p, issues).sender(), now)
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, o)
	}
	w := ctx.Stdout
	when := o.Planned.Format(time.RFC3339)
	line := fmt.Sprintf("✓ Queued %s for %s: %s", shortID(o.ID), o.Planned.Local().Format("Mon 2006-01-02 15:04"), o.Title)
	if sched != nil {
		line += fmt.Sprintf(" (%s: %s)", o.Name, sched)
	}
	fmt.Fprintln(w, line)
	printOutput(w, o, "  ")
	fmt.Fprintln(w, "Next: the post goes live on that date at the site, not now:")
	fmt.Fprintf(w, "  a site built from git: give the post that date (publishAt: %s) and merge it; the site hides it until then (docs/patterns/site-publish-queue.md)\n", when)
	fmt.Fprintf(w, "  Ghost: %s\n", tracker.InjectProject(p, fmt.Sprintf("issue-cli connector exec %s/cms -- sh departments/%s/cms-ghost.sh publish --file <it> --title \"<title>\" --kind post --at %s", o.Department, o.Department, when)))
	if o.URL == "" {
		fmt.Fprintln(w, "  its link once live: "+tracker.InjectProject(p, fmt.Sprintf("issue-cli output queue %s --url <link>", shortID(o.ID)))+" (keeps the date)")
	}
	fmt.Fprintln(w, "  on the day the lead's check-in marks it published: "+tracker.InjectProject(p, "issue-cli output release"))
	return nil
}

// parseQueueAt reads --at: "" (zero: the next free slot), a date (at the
// schedule's release time, else 09:00), a local date and time, or RFC 3339.
// A time already past is refused: release would mark it at once.
func parseQueueAt(v string, s *outputs.Schedule, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	loc := now.Location()
	var at time.Time
	var err error
	switch {
	case len(v) == len("2006-01-02"):
		at, err = time.ParseInLocation("2006-01-02", v, loc)
		if err == nil {
			h, m := 9, 0
			if s != nil {
				h, m = s.Hour, s.Minute
			}
			at = at.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
		}
	case len(v) == len("2006-01-02T15:04"):
		at, err = time.ParseInLocation("2006-01-02T15:04", v, loc)
	default:
		at, err = time.Parse(time.RFC3339, v)
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("--at %q: YYYY-MM-DD, YYYY-MM-DDTHH:MM (local) or an RFC 3339 time", v)
	}
	if at.Before(now) {
		return time.Time{}, fmt.Errorf("--at %s is past: give a time from now on (output publish puts out what is already live)", at.Format("2006-01-02 15:04"))
	}
	return at, nil
}

func runOutputUnqueue(ctx *Context, args []string) error {
	fs := newFlagSet("output unqueue", ctx)
	if err := parseFlagsArgs(ctx, fs, args, exactArgs(1, &usageError{msg: "usage: issue-cli output unqueue <id>"})); err != nil {
		return err
	}
	p := ctx.Project
	issues, _ := tracker.LoadIssues(p.IssueDir)
	o, err := outputs.Unqueue(p, fs.Arg(0), whoAmI(p, issues).sender(), ctx.now())
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, o)
	}
	fmt.Fprintf(ctx.Stdout, "✓ Out of the queue, approved again: %s %s\n", shortID(o.ID), o.Title)
	fmt.Fprintln(ctx.Stdout, "  If the post already carries its date at the site, take the date out there too.")
	return nil
}

// releaseResult is output release --json.
type releaseResult struct {
	Released []*outputs.Output `json:"released"`
	Held     []outputs.Held    `json:"held"`
	DryRun   bool              `json:"dry_run,omitempty"`
}

func runOutputRelease(ctx *Context, args []string) error {
	fs := newFlagSet("output release", ctx)
	dry := fs.Bool("dry-run", false, "say what would be released, write nothing")
	noVerify := fs.Bool("no-verify", false, "don't GET each URL before marking it published")
	if err := parseFlagsArgs(ctx, fs, args, maxArgs(1, &usageError{msg: "usage: issue-cli output release [<department>] [--dry-run] [--no-verify]"})); err != nil {
		return err
	}
	p := ctx.Project
	dept := ""
	if fs.NArg() == 1 {
		name, err := departmentFlag(p, fs.Arg(0))
		if err != nil {
			return err
		}
		dept = outputKey(name)
	}
	var verify outputs.Verify
	if !*noVerify {
		verify = httpLive
	}
	rel, held, err := outputs.Release(p, dept, verify, "release", ctx.now(), *dry)
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		if rel == nil {
			rel = []*outputs.Output{}
		}
		if held == nil {
			held = []outputs.Held{}
		}
		return writeJSON(ctx.Stdout, releaseResult{Released: rel, Held: held, DryRun: *dry})
	}
	printRelease(ctx.Stdout, p, dept, rel, held, *dry, ctx.now())
	return nil
}

// printRelease is release's text: what went published, what is held and
// why, else the queue's next time.
func printRelease(w io.Writer, p *tracker.Project, dept string, rel []*outputs.Output, held []outputs.Held, dry bool, now time.Time) {
	if len(rel) == 0 && len(held) == 0 {
		list, _ := outputs.Load(p)
		q := outputs.Queued(list, dept)
		if len(q) == 0 {
			fmt.Fprintln(w, "Nothing due for release: the queue is empty.")
			return
		}
		fmt.Fprintf(w, "Nothing due for release (%d queued; next %s, %s).\n", len(q), q[0].Planned.Local().Format("Mon 2006-01-02 15:04"), q[0].Title)
		return
	}
	verb := "Released"
	if dry {
		verb = "Would release (dry run)"
	}
	if len(rel) > 0 {
		fmt.Fprintf(w, "✓ %s %d:\n", verb, len(rel))
		for _, o := range rel {
			fmt.Fprintf(w, "  %s %s %s · %s · %s\n", o.Icon(), shortID(o.ID), o.Planned.Local().Format("2006-01-02 15:04"), o.Title, o.URL)
		}
	}
	if len(held) > 0 {
		fmt.Fprintf(w, "⚠ Held %d (still queued):\n", len(held))
		for _, h := range held {
			fmt.Fprintf(w, "  %s %s · %s: %s\n", shortID(h.Output.ID), h.Output.Planned.Local().Format("2006-01-02 15:04"), h.Output.Title, h.Why)
		}
	}
}

// httpLive is release's check: a GET of the URL answers 2xx.
func httpLive(u string) error {
	c := &http.Client{Timeout: releaseVerifyTimeout}
	resp, err := c.Get(u)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%s", resp.Status)
	}
	return nil
}

// publishSchedule is output publish's refusal on a department that paces
// its outputs: the post would go out now, past the queue. --now goes
// through with a warning.
func publishSchedule(ctx *Context, id string, now bool) error {
	p := ctx.Project
	list, _ := outputs.Load(p)
	o, err := outputs.Find(list, id)
	if err != nil {
		return nil // Publish names the error
	}
	s, _ := outputs.ScheduleFor(p, o.Department)
	if s == nil || o.State == outputs.StateQueued || !s.Paces(o.Kind) {
		return nil
	}
	if !now {
		return fmt.Errorf("%s releases on a schedule (%s): queue it instead, and it gets the next free date:\n  %s\nPublishing now anyway (the owner asked for it today): add --now",
			o.Name, s, tracker.InjectProject(p, fmt.Sprintf("issue-cli output queue %s --url <its link once live>", shortID(o.ID))))
	}
	fmt.Fprintf(ctx.Stderr, "warning: %s releases on a schedule (%s); --now publishes %s past it, and it takes today's slot\n", o.Name, s, shortID(o.ID))
	return nil
}

// releaseDueLine is the check-in's hint while queued outputs are due:
// "⚠ 2 queued outputs are due for release (marketing 2): issue-cli output
// release"; "" when none is.
func releaseDueLine(p *tracker.Project, now time.Time) string {
	if p == nil {
		return ""
	}
	list, _ := outputs.Load(p)
	by := outputs.DueByDepartment(list, now)
	if len(by) == 0 {
		return ""
	}
	var keys []string
	n := 0
	for k, c := range by {
		keys = append(keys, fmt.Sprintf("%s %d", k, c))
		n += c
	}
	sort.Strings(keys)
	what := "queued outputs are"
	if n == 1 {
		what = "queued output is"
	}
	return fmt.Sprintf("⚠ %d %s due for release (%s): %s", n, what, strings.Join(keys, ", "), tracker.InjectProject(p, "issue-cli output release"))
}

// printReleaseDue prints releaseDueLine in the commands a lead's check-in
// runs (job due, queue next, autostart next).
func printReleaseDue(ctx *Context) {
	if ctx.JSONOutput || ctx.Project == nil {
		return
	}
	if line := releaseDueLine(ctx.Project, ctx.now()); line != "" {
		fmt.Fprintln(ctx.Stdout, line)
	}
}

// leadTickRelease is the lead's daily release, run at every check-in:
// queued outputs whose planned time has passed and whose URL answers are
// marked published (held: the lead has nothing to do); one held back is
// said once per reason, so the lead looks at the site's build.
func leadTickRelease(ctx *Context, t *leadTicker) {
	proj := ctx.Project
	list, _ := outputs.Load(proj)
	if len(outputs.Due(list, t.now)) == 0 {
		return
	}
	rel, held, err := outputs.Release(proj, "", httpLive, "release", t.now, false)
	if err != nil {
		t.fail("release", err)
	}
	if len(rel) > 0 {
		var names []string
		for _, o := range rel {
			names = append(names, shortID(o.ID)+" "+o.Title)
		}
		t.held(fmt.Sprintf("release: %d queued output(s) published on their date: %s", len(rel), strings.Join(names, "; ")))
	}
	for _, h := range held {
		t.say("release-held:"+h.Output.ID+":"+tickKey(h.Why), fmt.Sprintf("release: %s %s held: %s  (%s)", shortID(h.Output.ID), h.Output.Title, h.Why, tracker.InjectProject(proj, "issue-cli output release --dry-run")))
	}
}

// printReleaseLine is department show's line on the department's release:
// schedule, its queue and the next free slot; nothing without one.
func printReleaseLine(w io.Writer, p *tracker.Project, key string, now time.Time) {
	s, err := outputs.ScheduleFor(p, key)
	if err != nil {
		fmt.Fprintf(w, "Release: ! %v (issue-cli health lint --check departments)\n", err)
		return
	}
	if s == nil {
		return
	}
	list, _ := outputs.Load(p)
	q := outputs.Queued(list, key)
	line := fmt.Sprintf("Release: %s · %d queued", s, len(q))
	var free []string
	for _, b := range s.Budgets {
		days, weeks := s.Taken(list, key, b.Kinds[0], "", now.Location())
		next, err := s.NextSlot(b.Kinds[0], days, weeks, now)
		if err != nil {
			continue
		}
		at := next.Local().Format("Mon 2006-01-02 15:04")
		if len(s.Budgets) > 1 {
			at = strings.Join(b.Kinds, ", ") + " " + at
		}
		free = append(free, at)
	}
	if len(free) > 0 {
		line += " · next free " + strings.Join(free, ", ")
	}
	fmt.Fprintln(w, line+" ("+tracker.InjectProject(p, "issue-cli outputs --queued")+")")
}
