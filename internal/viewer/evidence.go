package viewer

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/proof"
	"github.com/kacperwerema/dark-factory/internal/timeline"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The station's Evidence tab answers "is it proven?": the playtest shots
// each criterion points to, the proof report (the one prove --list and the
// criteria_proven gate read), the verdict, the change, the playtest per
// step, risk: comments and stale body text. Built only on ?tab=evidence;
// the label is built on every tab (station_tabs.go).

// EvidenceLabel is the tab's count chip. Class is green, amber or gray;
// Text is empty when the issue has no criteria checkboxes (D-3).
type EvidenceLabel struct {
	Text, Class string
}

// evidenceLabel follows D-3: every criterion proven is green; short is amber
// when the gate covers the issue or any link exists; criteria with no link
// at all on an issue the gate doesn't cover are grey ("n ticked · 0 linked").
func evidenceLabel(r proof.Report, required bool) EvidenceLabel {
	total := len(r.Criteria)
	if total == 0 {
		return EvidenceLabel{}
	}
	proven, ticked, linked := 0, 0, false
	for _, c := range r.Criteria {
		if c.Proven() {
			proven++
		}
		if c.Checked {
			ticked++
		}
		if len(c.Links) > 0 {
			linked = true
		}
	}
	switch {
	case proven == total:
		return EvidenceLabel{Text: strconv.Itoa(proven) + " / " + strconv.Itoa(total) + " proven", Class: "green"}
	case !required && !linked:
		return EvidenceLabel{Text: strconv.Itoa(ticked) + " ticked · 0 linked", Class: "gray"}
	}
	return EvidenceLabel{Text: strconv.Itoa(proven) + " / " + strconv.Itoa(total) + " proven", Class: "amber"}
}

// EvidenceTab is the tab's model.
type EvidenceTab struct {
	Label                 EvidenceLabel
	Proven, Total, Ticked int
	Required              bool
	Unlinked              bool
	NotStarted            bool

	Shots      []evShot
	ShotsRun   string
	ShotsBy    string
	ShotsEmpty string
	Other      []evOther
	// Stills are the images issue-cli evidence add saved in the issue's
	// <issues>/_evidence/<slug>/ folder, Files the other files there (a
	// profile, a text capture); StillsDir is that folder.
	Stills    []evStill
	Files     []evStill
	StillsDir string

	Criteria []evCriterion
	Strays   []evStray
	Ways     []string
	WaysFor  string
	Missing  []string

	Verdict  evVerdict
	Change   evChange
	Steps    []evStep
	Judged   string
	Words    []evWords
	Watch    []evRisk
	Stale    []StaleLine
	StaleRun bool

	RunPlaytest     string // ▶ Run playtest's URL when your playtest is due
	PlaytestCommand string
}

type evShot struct {
	Step, Title, Session string
	Proves               []string
	ProvesText           string
	State, StateClass    string
	Views                []evView
	Src                  string
	FailLine             string
	NoRun, Reduced       bool
	Large, Narrow        bool
}

// evView is one screen size of a shot. Src is empty when its file is gone.
type evView struct {
	Name, Label, Src string
	Failed, On       bool
	// Narrow is a phone-sized screen, shown at its own width.
	Narrow bool
}

type evStill struct {
	Name, Step, Src string
	// Size is a file's size for the Files card (ceoSizeText).
	Size string
}

type evOther struct {
	Session   string
	Steps     []string
	StepsText string
}

type evCriterion struct {
	ID, Text                string
	Visual, Checked, Proven bool
	Links                   []evLink
	Fixes                   []string
}

type evLink struct {
	Kind, Ref, Source string
	State, Class      string
	Changed           bool
}

type evStray struct {
	ID, Link string
}

type evVerdict struct {
	Status         string
	Merge, MergeAt string
	Head           string
	HasTests       bool
	TestsAt, Tests string
	TestsAfter     bool
	LastChangeSHA  string
	LastChangeAt   string
	FromDispatch   string
	Waiting        string
	CI             string
	CIClass        string
	Short          string
}

type evStep struct {
	ID, Session, Title  string
	Machine, MachineCls string
	Screens             string
	You, YouCls         string
}

type evWords struct {
	Step, At, Text, Source string
}

type evRisk struct {
	At, Text string
	None     bool
}

// evidenceIn is what buildEvidence reads: everything is loaded beforehand,
// so tests build the tab without a project on disk.
type evidenceIn struct {
	Prefix, Slug, Root string
	Status             string
	Report             proof.Report
	Required           bool
	PastDesign         bool
	Runs               []timeline.PlaytestRun
	Comments           []tracker.Comment
	Decisions          []tracker.Decision
	Body               string
	Transitions        []tracker.TransitionStat
	Change             evChange
	Total              string
	Waiting            time.Duration
	WaitKnown          bool
	CI                 *ciSummary
	Now                time.Time
	// RunPlaytest is where ▶ Run playtest posts ("" hides it); PlaytestCommand
	// is what it runs.
	RunPlaytest, PlaytestCommand string
	// Stills is the issue's evidence folder (tracker.ListEvidence), StillsDir
	// the folder.
	Stills    []tracker.EvidenceFile
	StillsDir string
	// Exists reports whether a shot file is on disk (os.Stat when nil).
	Exists func(string) bool
}

func buildEvidence(in evidenceIn) *EvidenceTab {
	if in.Exists == nil {
		in.Exists = func(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }
	}
	r := in.Report
	t := &EvidenceTab{Label: evidenceLabel(r, in.Required), Required: in.Required, Total: len(r.Criteria), Missing: r.Missing}
	t.RunPlaytest, t.PlaytestCommand = in.RunPlaytest, in.PlaytestCommand
	linked := false
	for _, c := range r.Criteria {
		if c.Proven() {
			t.Proven++
		}
		if c.Checked {
			t.Ticked++
		}
		linked = linked || len(c.Links) > 0
	}
	t.Unlinked = t.Total > 0 && !linked && !in.Required
	t.NotStarted = !in.PastDesign && r.Ref == "" && len(in.Runs) == 0

	t.Criteria, t.Strays = evidenceCriteria(r)
	for _, c := range t.Criteria {
		if !c.Proven && !t.Unlinked {
			t.WaysFor = c.ID
			t.Ways = proof.Ways(r.Slug, c.ID)
			break
		}
	}
	t.Shots, t.ShotsRun, t.ShotsBy, t.Other = evidenceShots(in)
	switch {
	case len(t.Shots) == 0 && len(in.Runs) == 0:
		t.ShotsEmpty = "No playtest run for this issue in its worktree or the project checkout."
	case len(t.Shots) == 0:
		t.ShotsEmpty = "No step proves a criterion yet; the latest run's steps are listed below."
	}
	t.Stills, t.Files = evidenceStills(in)
	t.StillsDir = in.StillsDir
	if rel, err := filepath.Rel(in.Root, in.StillsDir); err == nil && !strings.HasPrefix(rel, "..") && in.StillsDir != "" {
		t.StillsDir = filepath.ToSlash(rel) + "/"
	}
	t.Steps, t.Judged, t.Words = evidenceSteps(in)
	t.Verdict = evidenceVerdict(in, t)
	t.Change = in.Change
	for i := range t.Change.Commits {
		t.Change.Commits[i].When = evWhen(t.Change.Commits[i].At, in.Now)
	}
	t.Watch = evidenceWatch(in.Comments, in.Now)
	t.StaleRun = in.PastDesign
	if in.PastDesign {
		t.Stale = staleLines(in.Body, in.Decisions)
	}
	return t
}

func evidenceCriteria(r proof.Report) ([]evCriterion, []evStray) {
	var out []evCriterion
	for _, c := range r.Criteria {
		ec := evCriterion{ID: c.ID, Text: c.Text, Visual: c.Visual, Checked: c.Checked, Proven: c.Proven()}
		for _, l := range c.Links {
			el := evLink{Kind: l.Kind, Ref: l.Ref, Source: linkSource(l.Link), State: l.Check.State, Changed: l.Changed}
			switch {
			case l.Check.OK && l.Kind == tracker.ProofValue:
				el.Class = "rp"
			case l.Check.OK:
				el.Class = "ok"
			case strings.HasPrefix(l.Check.State, "failed") || l.Check.State == "not found" || l.Check.State == "missing":
				el.Class = "bad"
			default:
				el.Class = "st"
			}
			if l.Kind == tracker.ProofCommit {
				el.Ref = gitdir.ShortSHA(l.Ref)
			}
			if strings.HasPrefix(el.State, "stale") {
				el.State = "stale"
			}
			ec.Links = append(ec.Links, el)
			if !l.Check.OK && l.Check.Fix != "" && !c.Proven() {
				ec.Fixes = append(ec.Fixes, l.Check.Fix)
			}
		}
		out = append(out, ec)
	}
	var strays []evStray
	for _, s := range r.Strays {
		strays = append(strays, evStray{ID: s.ID, Link: proof.Describe(s.Link)})
	}
	return out, strays
}

// linkSource says where a link came from, as the criteria table shows it.
func linkSource(l proof.Link) string {
	switch l.Source {
	case proof.SourceTrailer:
		if l.Kind == tracker.ProofCommit {
			return "trailer"
		}
		return "trailer " + l.From
	case proof.SourcePlaytest:
		return "proves: in " + l.From
	}
	return "prove"
}

// linkedSteps are the step ids the criteria point to, in criterion order,
// each with the criteria it proves and its session when declared there.
type linkedStep struct {
	ID, Session string
	Proves      []string
}

func linkedSteps(r proof.Report) []linkedStep {
	var out []linkedStep
	at := map[string]int{}
	for _, c := range r.Criteria {
		for _, l := range c.Links {
			if l.Kind != tracker.ProofStep {
				continue
			}
			id := strings.ToUpper(l.Ref)
			i, ok := at[id]
			if !ok {
				i = len(out)
				at[id] = i
				out = append(out, linkedStep{ID: id})
			}
			if l.Source == proof.SourcePlaytest && out[i].Session == "" {
				out[i].Session = l.From
			}
			if !containsFold(out[i].Proves, c.ID) {
				out[i].Proves = append(out[i].Proves, c.ID)
			}
		}
	}
	return out
}

func failLine(vp timeline.PlaytestViewport) string {
	for _, c := range vp.Checks {
		if !c.Pass {
			s := c.Check
			if c.Actual != "" {
				s += ": " + c.Actual
			}
			return truncate(s, 160)
		}
	}
	for _, l := range vp.Layout {
		return truncate(strings.TrimSpace(l.Rule+" "+l.ID)+": "+l.Detail, 160)
	}
	return truncate(vp.Error, 160)
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// evidenceSteps is the Playtest card: each step's latest machine result and
// your verdict (the latest judge run, else an approval: / playtest: comment
// naming the step).
func evidenceSteps(in evidenceIn) ([]evStep, string, []evWords) {
	var steps []evStep
	judged := ""
	var words []evWords
	seen := map[string]bool{}
	add := func(session string, st timeline.PlaytestStep, machine *timeline.PlaytestStep) {
		key := session + "|" + strings.ToUpper(st.ID)
		if seen[key] {
			return
		}
		seen[key] = true
		row := evStep{ID: st.ID, Session: session, Title: st.Title, You: "—", YouCls: "muted"}
		if machine != nil {
			row.Machine, row.MachineCls = stepState(machine.Status)
			var names []string
			for _, vp := range machine.Viewports {
				if n := screenName(vp.Viewport); !containsFold(names, n) {
					names = append(names, n)
				}
			}
			row.Screens = strings.Join(names, " · ")
			// A judgement step has no machine verdict: the runner leaves it
			// pending for you.
			if machine.Judgement && machine.Status != "pass" && machine.Status != "fail" {
				row.Machine, row.MachineCls = "judgement step", "muted"
			}
		} else {
			row.Machine, row.MachineCls = "not run", "amber"
		}
		if jr, jst := latestRunWith(in.Runs, "judge", session, st.ID); jst != nil {
			if v := judgeVerdict(jst); v != "" {
				row.You = v + ", " + evWhen(jr.Started, in.Now)
				row.YouCls = "ok"
				if v == "fail" {
					row.YouCls = "bad"
				}
				judged = "judged in the viewer"
			}
		}
		if c, ok := stepComment(in.Comments, st.ID); ok {
			at, _ := tracker.CommentTime(c.Date)
			prefix, text, _ := strings.Cut(c.Text, ":")
			words = append(words, evWords{Step: st.ID, At: evWhen(at, in.Now), Text: strings.TrimSpace(text), Source: strings.ToLower(strings.TrimSpace(prefix)) + ": comment"})
			if row.YouCls == "muted" {
				row.You, row.YouCls = "said in a comment", "ok"
				if judged == "" {
					judged = "judged in chat"
				}
			}
		}
		steps = append(steps, row)
	}
	for _, r := range latestRuns(in.Runs, "auto") {
		for i := range r.Steps {
			add(r.Session, r.Steps[i], &r.Steps[i])
		}
	}
	for _, r := range latestRuns(in.Runs, "judge") {
		for _, st := range r.Steps {
			add(r.Session, st, nil)
		}
	}
	return steps, judged, words
}

// stepComment is the newest approval: or playtest: comment naming step id.
func stepComment(comments []tracker.Comment, id string) (tracker.Comment, bool) {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(id) + `\b`)
	var best tracker.Comment
	var bestAt time.Time
	found := false
	for _, c := range comments {
		lower := strings.ToLower(strings.TrimSpace(c.Text))
		if !strings.HasPrefix(lower, "approval:") && !strings.HasPrefix(lower, "playtest:") {
			continue
		}
		if !re.MatchString(c.Text) {
			continue
		}
		at, _ := tracker.CommentTime(c.Date)
		if !found || !at.Before(bestAt) {
			best, bestAt, found = c, at, true
		}
	}
	return best, found
}

func evidenceVerdict(in evidenceIn, t *EvidenceTab) evVerdict {
	r := in.Report
	v := evVerdict{Status: in.Status, FromDispatch: in.Total}
	for i := len(in.Transitions) - 1; i >= 0; i-- {
		if in.Transitions[i].MergeSHA != "" {
			v.Merge = gitdir.ShortSHA(in.Transitions[i].MergeSHA)
			v.MergeAt = evWhen(in.Transitions[i].TS, in.Now)
			break
		}
	}
	if v.Merge == "" && strings.HasPrefix(r.RefName, "work/") {
		v.Head = gitdir.ShortSHA(r.Ref)
	}
	if !r.TestsAt.IsZero() {
		v.HasTests = true
		v.TestsAt = evWhen(r.TestsAt, in.Now)
		v.Tests = testsSummary(in.Comments)
		v.TestsAfter = r.LastChange.IsZero() || !r.TestsAt.Before(r.LastChange) || r.TestsMatch != ""
	}
	if r.LastChangeSHA != "" {
		v.LastChangeSHA = gitdir.ShortSHA(r.LastChangeSHA)
		v.LastChangeAt = evWhen(r.LastChange, in.Now)
	}
	if in.WaitKnown && in.Waiting > 0 {
		v.Waiting = fmtSpan(in.Waiting)
	}
	if in.CI != nil && in.CI.State != "" {
		v.CI = "local CI " + in.CI.State + " after the merge"
		v.CIClass = map[string]string{"green": "ok", "red": "bad"}[in.CI.State]
	}
	var short []string
	for _, c := range t.Criteria {
		if c.Proven || t.Unlinked {
			continue
		}
		why := "no link"
		if len(c.Links) > 0 {
			why = c.Links[0].Kind + " " + c.Links[0].State
		}
		if l, ok := waitingLeadLink(c); ok {
			why = l.State
		}
		short = append(short, c.ID+" ("+why+")")
	}
	v.Short = strings.Join(short, ", ")
	return v
}

// testsSummary is the newest tests: comment's text, cut short.
func testsSummary(comments []tracker.Comment) string {
	var text string
	var last time.Time
	for _, c := range comments {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Text)), "tests:") {
			continue
		}
		at, _ := tracker.CommentTime(c.Date)
		if text == "" || !at.Before(last) {
			_, text, _ = strings.Cut(c.Text, ":")
			last = at
		}
	}
	return truncate(strings.TrimSpace(text), 180)
}

// evidenceWatch lists the risk: comments, newest last.
func evidenceWatch(comments []tracker.Comment, now time.Time) []evRisk {
	var out []evRisk
	for _, c := range comments {
		text := strings.TrimSpace(c.Text)
		if !strings.HasPrefix(strings.ToLower(text), "risk:") {
			continue
		}
		body := strings.TrimSpace(text[len("risk:"):])
		at, _ := tracker.CommentTime(c.Date)
		none := strings.EqualFold(strings.TrimRight(body, ". "), "none") || strings.HasPrefix(strings.ToLower(body), "none ")
		out = append(out, evRisk{At: evWhen(at, now), Text: body, None: none})
	}
	return out
}

// evWhen is a time as the tab shows it: the clock today, else the day and
// the clock this year, else the date.
func evWhen(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.In(time.Local)
	if now.IsZero() {
		now = time.Now()
	}
	now = now.In(time.Local)
	switch {
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("2 Jan 15:04")
	}
	return t.Format("2006-01-02")
}

// pastDesign: the issue's status comes after its path's design status (the
// first one named "… design"), or is a side status.
func pastDesign(wf *tracker.WorkflowConfig, status string) bool {
	design, cur := -1, -1
	i := 0
	for _, s := range wf.Statuses {
		if s.Optional {
			continue
		}
		if design < 0 && strings.Contains(strings.ToLower(s.Name), "design") {
			design = i
		}
		if strings.EqualFold(s.Name, status) {
			cur = i
		}
		i++
	}
	if cur < 0 {
		return true
	}
	if design < 0 {
		design = 0
	}
	return cur > design
}

// evidenceReport is the proof report the label and the tab read: the one
// issue-cli prove --list and the criteria_proven gate read.
func evidenceReport(proj *tracker.Project, issue *tracker.Issue, comments []tracker.Comment) proof.Report {
	return evidenceReportWith(nil, proj, issue, comments)
}

// evidenceReportWith is evidenceReport for a page that reads other sources
// through cache: one per request.
func evidenceReportWith(cache *timeline.Cache, proj *tracker.Project, issue *tracker.Issue, comments []tracker.Comment) proof.Report {
	root := projectRoot(proj)
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	return proof.CollectWith(cache, root, issue, comments)
}

// loadEvidenceTab gathers the tab's sources: the proof report, the playtest
// runs in the checkout and the worktree, comments, the change and the
// Timeline's totals.
func loadEvidenceTab(cache *timeline.Cache, proj *tracker.Project, prefix string, issue *tracker.Issue, wf *tracker.WorkflowConfig, report proof.Report) *EvidenceTab {
	root := projectRoot(proj)
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	worktree := filepath.Join(root, ".worktrees", issue.Slug)
	stats, _ := tracker.LoadStats(issue.FilePath)
	src := loadTimelineSources(cache, proj, issue, wf)
	tl := buildTimeline(src, timelineInput{Status: issue.Status, Now: time.Now(), WF: wf})
	// A run that can't be read is in report.Missing (proof.Collect).
	runs, _ := timeline.LoadPlaytestRuns(cache, issue.Slug, root, worktree)
	run := playtestRunURL(prefix+"/issue/"+issue.Slug, ownerAttention(proj, issue), wf)
	stills, stillsDir := loadStills(proj, issue.Slug)
	return buildEvidence(evidenceIn{
		Stills:          stills,
		StillsDir:       stillsDir,
		RunPlaytest:     run,
		PlaytestCommand: wf.PlaytestCommandFor(issue.Slug),
		Prefix:          prefix,
		Slug:            issue.Slug,
		Root:            root,
		Status:          issue.Status,
		Report:          report,
		Required:        wf.ProofRequired(issue),
		PastDesign:      pastDesign(wf, issue.Status),
		Runs:            runs,
		Comments:        src.Comments,
		Decisions:       src.Decisions,
		Body:            issue.BodyRaw,
		Transitions:     stats.Transitions,
		Change:          loadEvidenceChange(root, report.Ref, report.RefName, stats),
		Total:           timelineTotalLabel(proj, issue),
		Waiting:         tl.Waiting,
		WaitKnown:       tl.Known,
		CI:              tl.CI,
		Now:             time.Now(),
	})
}
