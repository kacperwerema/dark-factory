package viewer

import (
	"fmt"
	"sort"

	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/clilog"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/timeline"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The Timeline tab (?tab=timeline on the station): where an issue's time
// went, split into agent working, waiting on you and idle, and its life by
// status with commits, decisions, comments, tests and CI inline. It replaces
// the Agent Timeline list; every call that list showed is under the CLI calls
// filter. The rules are in docs/workflow-stats.md, "Timeline tab".

// Timeline filters (&show=).
const (
	showAll     = "all"
	showYou     = "you"
	showCommits = "commits"
	showTests   = "tests"
	showCLI     = "cli"
)

var timelineFilters = []struct{ Key, Label string }{
	{showAll, "All"}, {showYou, "Your actions"}, {showCommits, "Commits"}, {showTests, "Tests and CI"}, {showCLI, "CLI calls"},
}

// Segment kinds on the life bar.
const (
	segAgent   = timeline.KindAgent
	segWaiting = timeline.KindWaiting
	segIdle    = timeline.KindIdle
	segRework  = timeline.KindRework
)

// Timeline is the Timeline tab's view model.
type Timeline struct {
	Show     string
	InFlight bool
	// Known is false when no CLI call was found: agent, waiting and idle
	// time can't be split, only status times show.
	Known bool

	Start, End               time.Time
	Total                    time.Duration
	Working, Waiting, Idle   time.Duration
	Rework                   time.Duration
	Waits                    int
	IdleGaps                 int
	Loops                    []reworkLoop
	Commits, Merges, Calls   int
	Segments                 []barSegment
	StatusMarks              []barMark
	Ticks                    []barMark
	Bands                    []timelineBand
	Part                     []waitItem
	Words                    []wordItem
	WordCount, ApprovalCount int
	Open                     []openItem
	OpenCount                int
	CI                       *ciSummary
	Missing                  []missingSource
	SourceCount              int
	Read                     string
	// Stages is the By stage table, one row per status visit (the issue's
	// trace, fillStages); StagesNote names what it could not read;
	// TraceFile the command that prints it.
	Stages     []stageRow
	StagesNote string
	TraceFile  string
}

type barSegment struct {
	Kind string
	Pct  float64
	From time.Time
	To   time.Time
}

type barMark struct {
	Label string
	Pct   float64
	Width float64
}

type reworkLoop = timeline.Loop

type timelineBand struct {
	Status   string
	Start    time.Time
	End      time.Time
	Open     bool
	Working  time.Duration
	Waiting  time.Duration
	Idle     time.Duration
	Rework   time.Duration
	Note     string
	Events   []tlEvent
	CallRows int
}

// tlEvent is one row in a band. Row is "event", "wait", "idle", "loop" or
// "fold"; Chip and Tone style the kind chip.
type tlEvent struct {
	At      time.Time
	Row     string
	Chip    string
	Tone    string
	Text    string
	Note    string
	Quote   string // your words, shown under Text
	Mono    string
	Detail  string
	Actions []TimelineAction
	Folded  []string
	InLoop  bool
	Muted   bool
	show    map[string]bool
}

type waitItem struct {
	Label string
	Dur   time.Duration
	Pct   float64
}

type wordItem struct {
	Ref   string
	How   string
	Quote string
	Muted bool
}

type openItem struct {
	Text string
	Chip string
	Tone string
}

type ciSummary struct {
	SHA      string
	State    string
	Command  string
	Duration time.Duration
	At       time.Time
	Since    int
	SinceRed int
}

// timelineInput is what buildTimeline needs besides the sources: kept apart
// so tests can build a timeline without a project on disk.
type timelineInput struct {
	Status string
	Now    time.Time
	Show   string
	// OpenGated: the current status's exit needs your approval (only for an
	// issue in flight).
	OpenGated bool
	WF        *tracker.WorkflowConfig
}

// buildTimeline turns the sources into the tab. The split is
// timeline.Split's, the one the project aggregate uses. It reads nothing
// from disk.
func buildTimeline(src timelineSources, in timelineInput) Timeline {
	tl := Timeline{Show: normalizeShow(in.Show), Missing: src.Missing, SourceCount: 5}
	tl.Read = strings.Join(src.Read, " · ")

	r := timeline.Split(src.core(), timeline.In{Status: in.Status, Now: in.Now, OpenGated: in.OpenGated, WF: in.WF})
	tl.Start, tl.End, tl.InFlight = r.Start, r.End, r.InFlight
	if r.Total() == 0 {
		return tl
	}
	tl.Total = r.Total()
	tl.Known = r.Known
	bands, segs := r.Bands, r.Segs
	tl.Loops = r.Loops
	tl.Working, tl.Waiting, tl.Idle, tl.Rework = r.Working, r.Waiting, r.Idle, r.Rework
	tl.Waits, tl.IdleGaps = r.WaitCount, r.IdleGaps
	tl.Segments = barSegments(segs, tl.Start, tl.Total)
	tl.StatusMarks = statusMarks(bands, tl.Start, tl.Total)
	tl.Ticks = timeTicks(tl.Start, tl.End)

	for _, c := range src.Commits {
		if c.Merge {
			tl.Merges++
		} else {
			tl.Commits++
		}
	}
	tl.Calls = len(src.Calls)

	events := timelineEvents(src, in, segs, tl.Loops, tl.End)
	tl.Bands = fillBands(bands, events, segs, tl.Show, tl.End, len(src.Calls) > 0)
	tl.Part = waitItems(segs, src.Transitions, bands)
	tl.Words, tl.WordCount, tl.ApprovalCount = wordItems(src)
	if in.WF.IsLastStatus(in.Status) {
		tl.Open, tl.OpenCount = openItems(src)
	}
	tl.CI = ciSummaryFrom(src)
	return tl
}

func normalizeShow(s string) string {
	for _, f := range timelineFilters {
		if f.Key == s {
			return s
		}
	}
	return showAll
}

type lifeBand = timeline.Band

type seg = timeline.Seg

func bandAt(bands []lifeBand, t time.Time) *lifeBand { return timeline.BandAt(bands, t) }

func kindWithin(segs []seg, kind string, from, to time.Time) time.Duration {
	return timeline.KindWithin(segs, kind, from, to)
}

func barSegments(segs []seg, start time.Time, total time.Duration) []barSegment {
	if total <= 0 {
		return nil
	}
	var out []barSegment
	for _, s := range segs {
		out = append(out, barSegment{Kind: s.Kind, Pct: durPct(s.To.Sub(s.From), total), From: s.From, To: s.To})
	}
	return out
}

func statusMarks(bands []lifeBand, start time.Time, total time.Duration) []barMark {
	if total <= 0 {
		return nil
	}
	var out []barMark
	for _, b := range bands {
		out = append(out, barMark{Label: b.Status, Pct: durPct(b.From.Sub(start), total), Width: durPct(b.To.Sub(b.From), total)})
	}
	return out
}

// timeTicks puts at most eight round clock times under the bar.
func timeTicks(start, end time.Time) []barMark {
	total := end.Sub(start)
	steps := []time.Duration{5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}
	step := steps[len(steps)-1]
	for _, s := range steps {
		if total/s <= 7 {
			step = s
			break
		}
	}
	format := "15:04"
	if total > 36*time.Hour {
		format = "Mon 15:04"
	}
	ticks := []barMark{{Label: start.Local().Format(format), Pct: 0}}
	for t := start.Local().Truncate(step).Add(step); t.Before(end); t = t.Add(step) {
		p := durPct(t.Sub(start), total)
		if p < 7 || p > 93 {
			continue
		}
		ticks = append(ticks, barMark{Label: t.Format(format), Pct: p})
	}
	return append(ticks, barMark{Label: end.Local().Format(format), Pct: 100})
}

func durPct(d, total time.Duration) float64 {
	if total <= 0 {
		return 0
	}
	return float64(d) / float64(total) * 100
}

// Read-only issue-cli commands fold into one line; they change nothing.
var readCommands = map[string]bool{
	"show": true, "checklist": true, "context": true, "process": true, "next": true, "list": true,
	"search": true, "stats": true, "decisions": true, "whoami": true, "lead": true, "start": true,
	"help": true, "version": true, "ci": true, "telemetry": true, "data": true,
}

func isReadCall(c cliCall) bool {
	cmd := c.Cmd()
	if strings.HasPrefix(cmd, "-") {
		return true // a bare --help or --version
	}
	if cmd == "transition" && hasArg(c.Args, "--dry-run") {
		return c.Exit == nil || *c.Exit == 0
	}
	return readCommands[cmd]
}

func refusedCall(c cliCall) bool {
	return c.Failed()
}

func hasArg(args []string, a string) bool {
	for _, x := range args {
		if x == a {
			return true
		}
	}
	return false
}

// tlCollector gathers the timeline's rows: tag adds one with the filters
// that show it, marked InLoop when an event falls inside a rework loop.
type tlCollector struct {
	evs   []tlEvent
	loops []reworkLoop
}

func (k *tlCollector) tag(e tlEvent, filters ...string) {
	e.show = map[string]bool{}
	for _, f := range filters {
		e.show[f] = true
	}
	for _, l := range k.loops {
		if !e.At.Before(l.From) && !e.At.After(l.To) && e.Row == "event" {
			e.InLoop = true
		}
	}
	k.evs = append(k.evs, e)
}

// timelineEvents builds every row the bands can show, tagged with the
// filters that show it.
func timelineEvents(src timelineSources, in timelineInput, segs []seg, loops []reworkLoop, end time.Time) []tlEvent {
	k := &tlCollector{loops: loops}
	start := timeline.LifeStart(src.core())

	k.tag(tlEvent{At: start, Row: "event", Chip: "dispatch", Tone: "gray", Text: "Agent started", Detail: src.Prompt}, showAll, showCLI)

	// Each call as the old Agent Timeline showed it: comment text the clilog
	// redacted is filled from the issue's comments, and transitions carry
	// the workflow actions they ran.
	tes := make([]TimelineEvent, len(src.Calls))
	for i := range src.Calls {
		tes[i] = timelineEventFromRecord(callRecord(src.Calls[i]))
	}
	tes = FillRedactedComments(tes, src.Comments)
	tes = EnrichTimelineWithWorkflow(tes, in.WF, "")

	before := k.workEvents(src, tes, start, end)
	k.foldEvents(before, src.Calls, end)
	k.approvalEvents(src, in, end)
	k.commitEvents(src)
	k.runEvents(src, end)
	k.ciEvent(src)
	k.gapEvents(src, segs, end)
	k.cliEvents(src, tes)
	sortTimelineEvents(k.evs)
	return k.evs
}

// workEvents is the agent's work, grouped: same-kind writes in a row become
// one line. It returns the calls made before the agent started.
func (k *tlCollector) workEvents(src timelineSources, tes []TimelineEvent, start, end time.Time) []cliCall {
	var group []int
	flush := func() {
		if len(group) == 0 {
			return
		}
		calls := make([]cliCall, len(group))
		for j, i := range group {
			calls[j] = src.Calls[i]
		}
		if e, ok := groupEvent(calls, tes[group[0]], src); ok {
			k.tag(e, eventFilters(calls[0], tes[group[0]])...)
		}
		group = nil
	}
	var before []cliCall
	for i, c := range src.Calls {
		if c.At.Before(start) {
			before = append(before, c)
			continue
		}
		if c.At.After(end) || isReadCall(c) {
			flush()
			continue
		}
		if len(group) > 0 {
			first, last := src.Calls[group[0]], src.Calls[group[len(group)-1]]
			if groupKind(first) != groupKind(c) || c.At.Sub(last.At) > 2*time.Minute || groupKind(c) == "" {
				flush()
			}
		}
		group = append(group, i)
	}
	flush()
	return before
}

// foldEvents folds the calls before the agent started into one line, and
// every call after done into another.
func (k *tlCollector) foldEvents(before, calls []cliCall, end time.Time) {
	if len(before) > 0 {
		k.tag(tlEvent{At: before[0].At, Row: "fold", Chip: "folded", Tone: "gray", Muted: true,
			Text:   fmt.Sprintf("%s on the issue before the agent started (%s)", plural(len(before), "call", "calls"), callNames(before)),
			Folded: callLines(before)}, showAll)
	}

	// After done: every call folds into one line.
	var after []cliCall
	for _, c := range calls {
		if c.At.After(end) {
			after = append(after, c)
		}
	}
	if len(after) > 0 {
		k.tag(tlEvent{At: after[0].At, Row: "fold", Chip: "folded", Tone: "gray", Muted: true,
			Text:   fmt.Sprintf("%s (%s) until %s", plural(len(after), "call", "calls"), callNames(after), clock(after[len(after)-1].At, end)),
			Folded: callLines(after)}, showAll)
	}
}

// approvalEvents is each owner approval, with their words, and the move
// into the last status.
func (k *tlCollector) approvalEvents(src timelineSources, in timelineInput, end time.Time) {
	said := approvalWords(src)
	for i, r := range src.Transitions {
		if r.ApprovedAt != nil {
			e := tlEvent{At: *r.ApprovedAt, Row: "event", Chip: "you", Tone: "amber", Text: "Approved → " + r.To, Note: "no words recorded"}
			if a, ok := said[i]; ok {
				e.Note, e.Quote = "", a.Words
			}
			k.tag(e, showAll, showYou)
		}
		if in.WF.IsLastStatus(r.To) && !r.TS.After(end) {
			k.tag(tlEvent{At: r.TS, Row: "event", Chip: "done", Tone: "green", Text: r.From + " → done"}, showAll)
		}
	}
}

// commitEvents is the branch's commits and merges of main.
func (k *tlCollector) commitEvents(src timelineSources) {
	for _, c := range src.Commits {
		if c.Merge {
			k.tag(tlEvent{At: c.At, Row: "event", Chip: "merge", Tone: "gray", Mono: gitdir.ShortSHA(c.SHA), Text: "main merged into the branch", Muted: true}, showAll, showCommits)
			continue
		}
		k.tag(tlEvent{At: c.At, Row: "event", Chip: "commit", Tone: "purple", Mono: gitdir.ShortSHA(c.SHA), Text: c.Subject}, showAll, showCommits)
	}
}

// runEvents is the playtest runs: the owner's judge runs and ux-test runs.
func (k *tlCollector) runEvents(src timelineSources, end time.Time) {
	for i, r := range src.Runs {
		if r.Started.After(end) {
			continue
		}
		failed := r.Failed()
		if r.Mode == "judge" {
			tone, text := "green", "Your playtest: "+stepSummary(r)
			if len(failed) > 0 {
				tone = "red"
			}
			k.tag(tlEvent{At: r.Started, Row: "event", Chip: "playtest", Tone: tone, Text: text}, showAll, showYou, showTests)
			continue
		}
		text := fmt.Sprintf("ux-test %s: all %d steps pass", r.Session, len(r.Steps))
		filters := []string{showTests}
		if len(failed) > 0 {
			text = fmt.Sprintf("ux-test %s: %d of %d steps failed", r.Session, len(failed), len(r.Steps))
			if next := nextPassingRun(src.Runs[i+1:], r); next != nil {
				text += ", all pass at " + next.Started.Local().Format("15:04")
			}
			filters = append(filters, showAll)
		}
		tone := "green"
		if len(failed) > 0 {
			tone = "gray"
		}
		k.tag(tlEvent{At: r.Started, Row: "event", Chip: "ux-test", Tone: tone, Text: text}, filters...)
	}
}

// ciEvent is the newest Local CI run on main.
func (k *tlCollector) ciEvent(src timelineSources) {
	if len(src.CI) == 0 {
		return
	}
	r := src.CI[0]
	tone := "green"
	if r.State != "green" {
		tone = "red"
	}
	k.tag(tlEvent{At: r.Started, Row: "event", Chip: "CI", Tone: tone, Mono: gitdir.ShortSHA(r.SHA),
		Text: fmt.Sprintf("Local CI on main: %s, %s, %s", r.State, strings.Join(r.Commands, ", "), fmtDur(r.Duration))}, showAll, showTests)
}

// gapEvents is the waits on the owner, the idle gaps and the rework loops.
func (k *tlCollector) gapEvents(src timelineSources, segs []seg, end time.Time) {
	for _, s := range segs {
		switch s.Kind {
		case segWaiting:
			k.tag(tlEvent{At: s.From, Row: "wait", Text: "Waiting on you · " + fmtDur(s.To.Sub(s.From)), Note: waitLabel(s, src.Transitions)}, showAll, showYou, showCLI)
		case segIdle:
			k.tag(tlEvent{At: s.From, Row: "idle", Text: "Idle · " + fmtDur(s.To.Sub(s.From)), Note: "no CLI call or commit"}, showAll, showCLI)
		}
	}
	for _, l := range k.loops {
		note := "until " + clock(l.To, end)
		if len(src.Calls) > 0 {
			note = fmtDur(l.Agent) + " of agent time, " + note
		}
		k.tag(tlEvent{At: l.From, Row: "loop", Text: l.Label, Note: note}, showAll, showCLI)
	}
}

// cliEvents is the CLI calls: the old Agent Timeline's rows, reads in a row
// folded into one.
func (k *tlCollector) cliEvents(src timelineSources, tes []TimelineEvent) {
	var reads []cliCall
	var readIdx []int
	flushReads := func() {
		switch len(reads) {
		case 0:
		case 1:
			c := reads[0]
			k.tag(tlEvent{At: c.At, Row: "event", Chip: c.Cmd(), Tone: "gray", Text: cliSummary(tes[readIdx[0]], c, src), Muted: true, Mono: c.At.Local().Format("15:04:05")}, showCLI)
		default:
			k.tag(tlEvent{At: reads[0].At, Row: "fold", Chip: "folded", Tone: "gray", Muted: true, Mono: reads[0].At.Local().Format("15:04:05"),
				Text: fmt.Sprintf("%d reads: %s", len(reads), callNames(reads)), Folded: callLines(reads)}, showCLI)
		}
		reads, readIdx = nil, nil
	}
	for i, c := range src.Calls {
		if isReadCall(c) {
			reads = append(reads, c)
			readIdx = append(readIdx, i)
			continue
		}
		flushReads()
		k.tag(cliEvent(c, tes[i], src), showCLI)
	}
	flushReads()
}

// cliEvent is one write call's row: long text clipped (the call opens in
// full), refused calls red, transitions blue, decisions green.
func cliEvent(c cliCall, te TimelineEvent, src timelineSources) tlEvent {
	e := tlEvent{At: c.At, Row: "event", Chip: te.Kind, Tone: "gray", Text: cliSummary(te, c, src), Detail: resolveText(te.Detail, src), Actions: te.Actions, Mono: c.At.Local().Format("15:04:05")}
	if len(e.Text) > 160 {
		// update --body, decide --text …: the line stays short, the
		// call opens in full.
		if e.Detail == "" {
			e.Detail = resolveText(strings.Join(c.Args, " "), src)
		}
		e.Text = truncRunes(e.Text, 157) + "..."
	}
	switch {
	case refusedCall(c):
		e.Chip, e.Tone = "refused", "red"
	case te.Kind == "transition":
		e.Tone = "blue"
	case te.Kind == "decide":
		e.Tone = "green"
	}
	return e
}

// sortTimelineEvents orders the rows by time. At the same second a loop
// opens before its events, and a wait or an idle gap starts after the calls
// that led into it.
func sortTimelineEvents(evs []tlEvent) {
	rank := map[string]int{"loop": 0, "event": 1, "fold": 1, "wait": 2, "idle": 2}
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].At.Equal(evs[j].At) {
			return rank[evs[i].Row] < rank[evs[j].Row]
		}
		return evs[i].At.Before(evs[j].At)
	})
}

func nextPassingRun(later []playtestRun, r playtestRun) *playtestRun {
	for i := range later {
		if later[i].Mode == r.Mode && later[i].Session == r.Session && len(later[i].Failed()) == 0 {
			return &later[i]
		}
	}
	return nil
}

func stepSummary(r playtestRun) string {
	var parts []string
	for _, s := range r.Steps {
		parts = append(parts, s.ID+" "+s.Status)
	}
	return strings.Join(parts, ", ")
}

func cliSummary(te TimelineEvent, c cliCall, src timelineSources) string {
	s := resolveText(te.Summary, src)
	if c.Cmd() == "check" && len(c.Args) > 2 {
		s = "check: " + strings.Join(c.Args[2:], " ")
	}
	if te.FromStatus != "" {
		s += " (" + te.FromStatus + " → " + te.ToStatus + ")"
	}
	if hasArg(c.Args, "--dry-run") {
		s += " --dry-run"
	}
	return s
}

func callNames(calls []cliCall) string {
	count := map[string]int{}
	var order []string
	for _, c := range calls {
		n := c.Cmd()
		if count[n] == 0 {
			order = append(order, n)
		}
		count[n]++
	}
	var parts []string
	for _, n := range order {
		if count[n] > 1 {
			parts = append(parts, fmt.Sprintf("%s ×%d", n, count[n]))
		} else {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, ", ")
}

func callLines(calls []cliCall) []string {
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = c.At.Local().Format("15:04:05") + "  " + strings.Join(c.Args, " ")
	}
	return out
}

// groupKind is how writes group into one line; "" never groups.
func groupKind(c cliCall) string {
	switch c.Cmd() {
	case "decide":
		return "decide"
	case "append", "replace":
		return "section"
	case "check":
		return "check"
	}
	return ""
}

func eventFilters(c cliCall, te TimelineEvent) []string {
	if c.Cmd() == "comment" {
		prefix := commentPrefix(callText(c))
		if clilog.IsPlaceholder(callText(c)) {
			prefix = strings.TrimPrefix(te.Kind, "comment-")
		}
		switch prefix {
		case "tests", "playtest", "ci":
			return []string{showAll, showTests}
		}
	}
	if c.Cmd() == "decide" {
		return []string{showAll, showYou}
	}
	return []string{showAll}
}

// groupEvent is the All-filter line for a run of same-kind writes.
func groupEvent(group []cliCall, te TimelineEvent, src timelineSources) (tlEvent, bool) {
	c := group[0]
	e := tlEvent{At: c.At, Row: "event", Tone: "gray"}
	switch c.Cmd() {
	case "decide":
		e.Chip, e.Tone = "decide", "green"
		var parts []string
		for _, g := range group {
			parts = append(parts, decisionLabel(g, src.Decisions))
		}
		e.Text = plural(len(group), "decision", "decisions") + ": " + strings.Join(parts, " · ")
	case "append", "replace":
		e.Chip = "section"
		var names []string
		seen := map[string]bool{}
		for _, g := range group {
			n := flagValue(g.Args, "--section")
			if n == "" {
				n = "body"
			}
			if !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
		e.Text = joinAnd(names) + " written"
	case "check":
		e.Chip = "check"
		var ids []string
		for _, g := range group {
			if len(g.Args) > 2 {
				ids = append(ids, g.Args[2:]...)
			}
		}
		e.Text = plural(len(ids), "box", "boxes") + " ticked: " + strings.Join(ids, " ")
		if len(ids) == 1 {
			e.Text = "1 box ticked: " + ids[0]
		}
	case "comment":
		text := commentText(c, te, src)
		e.Chip = "comment"
		if p := commentPrefix(text); p != "" {
			e.Chip = p
		}
		if e.Chip == "tests" {
			e.Tone = "green"
		}
		e.Text = firstLine(text)
		if len(text) > len(e.Text) {
			e.Detail = text
		}
	case "transition":
		if !refusedCall(c) {
			return e, false
		}
		e.Chip, e.Tone = "refused", "red"
		e.Text = "transition → " + flagValue(c.Args, "--to") + " refused"
		if c.ErrClass != "" {
			e.Text += ": " + strings.ReplaceAll(c.ErrClass, "_", " ")
		}
		if hasArg(c.Args, "--dry-run") {
			e.Text += " (dry run)"
		}
	case "retrospective":
		e.Chip, e.Text = "retro", "retrospective saved"
	default:
		e.Chip = c.Cmd()
		e.Text = resolveText(strings.Join(c.Args, " "), src)
		if len(e.Text) > 140 {
			e.Text = truncRunes(e.Text, 137) + "..."
		}
	}
	return e, true
}

// commentText is a comment call's text: what FillRedactedComments put in
// the event when the clilog redacted it, else the call's own text.
func commentText(c cliCall, te TimelineEvent, src timelineSources) string {
	text := callText(c)
	if clilog.IsPlaceholder(text) {
		if te.Detail != "" {
			return te.Detail
		}
		if te.Summary != "comment" {
			return te.Summary
		}
		return resolveText(text, src)
	}
	return text
}

// callText is a comment call's text: --text, else the positional after the
// slug.
func callText(c cliCall) string {
	if t := flagValue(c.Args, "--text"); t != "" {
		return t
	}
	if len(c.Args) > 2 && !strings.HasPrefix(c.Args[2], "--") {
		return c.Args[2]
	}
	return ""
}

func commentPrefix(text string) string {
	if i := strings.Index(text, ":"); i > 0 && i < 20 {
		p := strings.ToLower(strings.TrimSpace(text[:i]))
		if isSimpleWord(p) {
			return p
		}
	}
	return ""
}

// decisionLabel names the D-n a decide call recorded. The decision line
// drops a trailing period from --text, so a redacted call is also matched by
// its --quote.
func decisionLabel(c cliCall, decisions []tracker.Decision) string {
	text, quote := flagValue(c.Args, "--text"), flagValue(c.Args, "--quote")
	norm := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), ".") }
	for _, d := range decisions {
		q := strings.Trim(d.Quote, `"`)
		redacted := clilog.IsPlaceholder(text) && (text == clilog.Placeholder(d.Text) || text == clilog.Placeholder(d.Text+".") ||
			(q != "" && quote == clilog.Placeholder(q)))
		if text != "" && (norm(d.Text) == norm(text) || redacted) {
			if d.Quote != "" {
				return d.ID + ` "` + strings.Trim(d.Quote, `"`) + `"`
			}
			return d.ID
		}
	}
	return "decision recorded"
}

// resolveText swaps each redacted value (clilog.Placeholder, cli/clilog-…
// D-6) for the comment or decision text from the issue it was made from. A
// value with no match stays a placeholder.
func resolveText(s string, src timelineSources) string {
	if !strings.Contains(s, "‹text") {
		return s
	}
	for _, c := range src.Comments {
		s = strings.ReplaceAll(s, clilog.Placeholder(c.Text), c.Text)
	}
	for _, d := range src.Decisions {
		s = strings.ReplaceAll(s, clilog.Placeholder(d.Text), d.Text)
	}
	return s
}
