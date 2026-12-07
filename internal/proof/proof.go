// Package proof links an issue's acceptance criteria to their proof and
// checks every link. Links come from three places: `Proves:` trailers on the
// work branch's own commits, `proves:` on playtest steps (copied into each
// run's results.yaml), and `issue-cli prove` (the data sidecar's "proofs").
// Nothing is copied: each link points at something that exists, and Collect
// checks it every time it reads it.
package proof

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/timeline"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func init() {
	tracker.SetProofChecker(func(w *tracker.WorkflowConfig, issue *tracker.Issue, comments []tracker.Comment) error {
		r := Collect(w.RepoRoot, issue, comments)
		if w.DeferOwnerProof {
			return YOLOGateError(r)
		}
		return GateError(r)
	})
	tracker.SetReferenceChecker(func(w *tracker.WorkflowConfig, issue *tracker.Issue) error {
		return ReferenceError(w.RepoRoot, issue)
	})
}

// Where a link came from.
const (
	SourceProve    = "prove"
	SourceTrailer  = "trailer"
	SourcePlaytest = "playtest"
)

// Link is one criterion → proof link.
type Link struct {
	Kind string `json:"kind"` // tracker.ProofTest, ProofStep, …
	Ref  string `json:"ref"`
	// Source is where the link was declared; From names it (the commit
	// sha or the playtest session).
	Source string `json:"source"`
	From   string `json:"from,omitempty"`
	// Changed: a prove link whose criterion text differs from the text it
	// was linked to (the box was rewritten or renumbered since).
	Changed bool `json:"changed,omitempty"`
	// Owner: a link to a playtest judgement step, which only the owner's
	// playtest passes.
	Owner bool `json:"owner,omitempty"`
	// Stale: a playtest link from a run whose step id is no longer in the
	// session file (renumbered or removed since); it proves nothing.
	Stale bool `json:"stale,omitempty"`
	// Lead: a lead link, proven only by the lead's run of its command
	// (lead.go).
	Lead bool `json:"lead,omitempty"`
}

// Check is a link's check result.
type Check struct {
	OK    bool   `json:"ok"`
	State string `json:"state"`
	// Fix says what makes a failing check pass.
	Fix string `json:"fix,omitempty"`
}

// CheckedLink is a link with its check result.
type CheckedLink struct {
	Link
	Check Check `json:"check"`
	// OwnerPassed: an Owner link whose step the owner's own playtest (a
	// judge-mode run) passed last. A ux-test pass of a judgement step only
	// checks the parts are there; it is not the owner's look.
	OwnerPassed bool `json:"owner_passed,omitempty"`
}

// Criterion is one acceptance criterion with its links.
type Criterion struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
	Visual  bool   `json:"visual"`
	// Owner says why only the owner can prove the criterion; "" when anyone
	// can (owner.go).
	Owner string        `json:"owner,omitempty"`
	Links []CheckedLink `json:"links"`
	// Hold says why a proven criterion's box stays open: an after-install
	// check the lead hasn't passed yet, or a step that claims it and hasn't
	// passed (hold.go). "" when its proof may tick it.
	Hold string `json:"hold,omitempty"`
}

// Proven reports whether any link passes its check.
func (c Criterion) Proven() bool {
	for _, l := range c.Links {
		if l.Check.OK {
			return true
		}
	}
	return false
}

// Stray is a declared link naming a criterion id the issue doesn't have.
type Stray struct {
	ID string `json:"id"`
	Link
}

// Report is everything Collect found for one issue.
type Report struct {
	Slug     string      `json:"slug"`
	Ref      string      `json:"ref,omitempty"`
	RefName  string      `json:"ref_name,omitempty"`
	Criteria []Criterion `json:"criteria"`
	Strays   []Stray     `json:"strays,omitempty"`
	// OwnerBoxes is the unticked boxes other than criteria that are the
	// owner's: a guided check left them, ## Human Testing, or "(owner)".
	OwnerBoxes []OwnerItem `json:"owner_boxes,omitempty"`
	// Missing names the sources that could not be read.
	Missing []string `json:"missing,omitempty"`
	// TestsAt is the newest tests: comment (zero: none). LastChange and
	// LastChangeSHA are the newest commit that changed code, the one a test
	// link's report must come after.
	TestsAt       time.Time `json:"tests_at,omitzero"`
	LastChange    time.Time `json:"last_change,omitzero"`
	LastChangeSHA string    `json:"last_change_sha,omitempty"`
	// TestsMatch is the branch commit the newest tests: comment's named
	// commit matched when the comment is older than LastChange: the same
	// commit or one above it, or one with its patch (amended or rebased
	// after the run). The report then counts as after the last change.
	TestsMatch string `json:"tests_match,omitempty"`
	// judgement maps each playtest judgement step id (upper case) to its
	// session, for JudgementHint.
	judgement map[string]string
	// guided maps each box a guided check left to the owner (upper case)
	// to its step, for OwnerHint.
	guided map[string]guidedLeft
}

// Unproven returns the criteria with no passing link.
func (r Report) Unproven() []Criterion {
	var out []Criterion
	for _, c := range r.Criteria {
		if !c.Proven() {
			out = append(out, c)
		}
	}
	return out
}

// Collect reads every link for issue's criteria and checks each one. root is
// the project checkout; the issue's branch and worktree are FindIssueRef's.
// It never fails: a source it can't read is listed in Missing.
func Collect(root string, issue *tracker.Issue, comments []tracker.Comment) Report {
	return CollectWith(nil, root, issue, comments)
}

// CollectWith is Collect reading the files many issues share through cache
// (nil reads them from disk): a page with several issues, or one that reads
// the same sources again for its own tabs, passes one per request. Nothing
// it reads outlives the request: a report is never kept, because it rests on
// comments, sidecars, playtest runs and other issues' stats that no head
// or mtime of the issue's own would show changing.
func CollectWith(cache *timeline.Cache, root string, issue *tracker.Issue, comments []tracker.Comment) Report {
	return collect(cache, root, issue, comments, false)
}

// CollectOwners is Collect for the owner-box test alone (OwnerBoxWhy,
// OwnerTicks, JudgementHint): each criterion's Owner and the other owner
// boxes, which rest on the issue's playtest runs, guided checks, prove links
// and box text. It skips what only proof reads, the branch's commit walk
// (merge-base, log), the test file search and each link's check, so a box
// listing runs no git command of the proof's own. Links carry no Check.
func CollectOwners(root string, issue *tracker.Issue, comments []tracker.Comment) Report {
	return collect(nil, root, issue, comments, true)
}

func collect(cache *timeline.Cache, root string, issue *tracker.Issue, comments []tracker.Comment, ownersOnly bool) Report {
	if root == "" {
		root, _ = os.Getwd()
	}
	stats, _ := tracker.LoadStats(issue.FilePath)
	at := FindIssueRef(root, issue, stats.Transitions)
	worktree := at.Worktree
	r := Report{Slug: issue.Slug}
	criteria := tracker.Criteria(issue.BodyRaw)
	byID := map[string]int{}
	for i, it := range criteria {
		byID[strings.ToUpper(it.ID)] = i
		r.Criteria = append(r.Criteria, Criterion{ID: it.ID, Text: it.Label(), Checked: it.Checked, Visual: tracker.IsVisualCriterion(it.Text), Links: []CheckedLink{}})
	}
	prefixes := CriteriaPrefixes(criteria)

	r.Ref, r.RefName = at.Ref, at.Name
	c := &checker{cache: cache, root: root, worktree: worktree, ref: r.Ref, miss: at.Miss, slug: issue.Slug, issuesDir: issuesRoot(issue), statsPath: tracker.StatsSidecarPath(issue.FilePath), tests: map[string]Check{}}
	c.goModule = IsGoModule(worktree) || IsGoModule(root)
	if r.Ref == "" {
		r.Missing = append(r.Missing, at.Miss+" (no recorded branch head or merge sha either: test and commit links can't be checked)")
	}
	var reportText string
	c.reportAt, reportText, c.hasReport = lastTestsComment(comments)

	add := func(id string, l Link) {
		i, ok := byID[strings.ToUpper(id)]
		if !ok {
			r.Strays = append(r.Strays, Stray{ID: id, Link: l})
			return
		}
		r.Criteria[i].Links = append(r.Criteria[i].Links, CheckedLink{Link: l})
	}

	// Trailers on the branch's own commits.
	var commits []commit
	var err error
	if !ownersOnly {
		commits, err = c.branchCommits(stats)
	}
	if err != nil {
		r.Missing = append(r.Missing, "git log on "+r.RefName+": "+err.Error())
	}
	c.commits = commits
	if lc, ok := lastChange(commits); ok {
		c.lastChange, r.LastChange, r.LastChangeSHA = lc.at, lc.at, lc.sha
		c.lastChangeSHA = lc.sha
		if c.hasReport && c.reportAt.Before(lc.at) {
			if m, ok := testedLastChange(root, reportText, commits, lc); ok {
				c.reportMatch, r.TestsMatch = true, m
			}
		}
	}
	if c.hasReport {
		r.TestsAt = c.reportAt
	}
	for _, cm := range commits {
		for _, value := range cm.proves {
			ids, tests := splitTrailer(value, prefixes...)
			if title, ok := unquotedTitle(value, prefixes...); ok && len(ids) > 0 {
				// "Proves: AC1 <it() title>" without quotes: the whole
				// rest of the line is one test when a test file has it.
				if c.findTests([]string{title}); c.tests[title].OK {
					tests = []string{title}
				}
			}
			for _, id := range ids {
				if len(tests) == 0 {
					add(id, Link{Kind: tracker.ProofCommit, Ref: cm.sha, Source: SourceTrailer, From: gitdir.ShortSHA(cm.sha)})
				}
				for _, t := range tests {
					add(id, Link{Kind: tracker.ProofTest, Ref: t, Source: SourceTrailer, From: gitdir.ShortSHA(cm.sha)})
				}
			}
		}
	}

	// proves: on playtest steps.
	runs, problems := timeline.LoadPlaytestRuns(cache, issue.Slug, root, worktree)
	r.Missing = append(r.Missing, problems...)
	c.steps = latestSteps(runs)
	current := currentSessionSteps(cache, root, issue)
	for _, d := range declaredSteps(runs) {
		l := Link{Kind: tracker.ProofStep, Ref: d.step, Source: SourcePlaytest, From: d.session}
		if ids, ok := current[d.session]; ok && !ids[strings.ToUpper(d.step)] {
			l.Stale = true
		}
		add(d.criterion, l)
	}

	// issue-cli prove links.
	store, err := tracker.LoadData(issue.FilePath)
	if err != nil {
		r.Missing = append(r.Missing, "data sidecar: "+err.Error())
	}
	c.leadRuns = store.LeadRuns
	ids := make([]string, 0, len(store.Proofs))
	for id := range store.Proofs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, pl := range store.Proofs[id] {
			l := Link{Kind: pl.Kind, Ref: pl.Ref, Source: SourceProve, Lead: pl.Kind == tracker.ProofLead}
			if i, ok := byID[strings.ToUpper(id)]; ok && pl.Criterion != "" && strings.TrimSpace(pl.Criterion) != strings.TrimSpace(criteria[i].Text) {
				l.Changed = true
			}
			add(id, l)
		}
	}

	if ownersOnly {
		r.markOwner(issue, judgementSteps(runs, current), ownerPassedSteps(runs), guidedOwnerBoxes(root, worktree, issue.Slug))
		return r
	}

	var tests []string
	for _, cr := range r.Criteria {
		for _, l := range cr.Links {
			if l.Kind == tracker.ProofTest {
				tests = append(tests, l.Ref)
			}
		}
	}
	c.findTests(tests)
	steps := stepSessions(runs)
	for i := range r.Criteria {
		for j := range r.Criteria[i].Links {
			l := r.Criteria[i].Links[j].Link
			r.Criteria[i].Links[j].Check = c.check(l)
			if l.Stale {
				r.Criteria[i].Links[j].Check = staleStep(l, current[l.From])
			}
			if fix := stepIDHint(issue, steps, r.Criteria[i].ID, l); fix != "" && !r.Criteria[i].Links[j].Check.OK {
				r.Criteria[i].Links[j].Check.Fix = fix
			}
		}
	}
	// A trailer's test that is gone, with a newer test link on the same
	// criterion: the old commit can't be reworded, so say what replaced it.
	found := func(n string) bool { return c.tests[n].OK }
	for i := range r.Criteria {
		links := r.Criteria[i].Links
		for j, l := range links {
			if l.Kind != tracker.ProofTest || c.tests[l.Ref].OK {
				continue
			}
			if newer, ok := supersededIn(links, j, found); ok {
				links[j].Check = Check{State: "superseded by " + newer.Ref + " (" + linkFrom(newer.Link) + "); prove --run skips it"}
			}
		}
	}
	r.markHolds(comments)
	r.markOwner(issue, judgementSteps(runs, current), ownerPassedSteps(runs), guidedOwnerBoxes(root, worktree, issue.Slug))
	return r
}

// CriteriaPrefixes are the id prefixes of the criteria boxes, one per
// criteria section in body order ("AC", and "ACL" for boxes under
// "## Acceptance criteria (lead, …)"); ["AC"] when no box has an id.
func CriteriaPrefixes(items []tracker.CheckboxItem) []string {
	var out []string
	for _, it := range items {
		if it.ID == "" {
			continue
		}
		p := strings.TrimRightFunc(it.ID, func(r rune) bool { return r >= '0' && r <= '9' })
		if !slices.ContainsFunc(out, func(q string) bool { return strings.EqualFold(p, q) }) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{"AC"}
	}
	return out
}

// isCriterionID reports whether word is shaped like a criterion id with
// one of prefixes (AC if none): letters, then a number.
func isCriterionID(word string, prefixes []string) bool {
	m := idShapeRe.FindStringSubmatch(word)
	if m == nil {
		return false
	}
	if len(prefixes) == 0 {
		prefixes = []string{"AC"}
	}
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.EqualFold(m[1], p) })
}

var idShapeRe = regexp.MustCompile(`^([A-Za-z]+)\d+$`)

// splitTrailer reads one Proves: value ("AC1, AC3 TestA TestB"): words
// shaped like a criterion id (a criteria prefix plus a number) are ids,
// the rest test names. A quoted string ("…" or '…') is one test name, so a
// JS/TS it() or describe() title with spaces, colons or parentheses links
// whole.
func splitTrailer(value string, prefixes ...string) (ids, tests []string) {
	for _, w := range trailerWords(value) {
		if !w.quoted && isCriterionID(w.text, prefixes) {
			ids = append(ids, strings.ToUpper(w.text))
			continue
		}
		tests = append(tests, w.text)
	}
	return ids, tests
}

// unquotedTitle is the rest of a Proves: value after its leading criterion
// ids, as one string, when that rest is several words and holds no quote: a
// JS/TS it() title written without quotes. Collect links it whole when a
// test file has it, and word by word otherwise.
func unquotedTitle(value string, prefixes ...string) (string, bool) {
	sep := func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == ';' }
	rest := value
	for {
		rest = strings.TrimLeftFunc(rest, sep)
		end := strings.IndexFunc(rest, sep)
		if end < 0 {
			end = len(rest)
		}
		if !isCriterionID(rest[:end], prefixes) {
			break
		}
		rest = rest[end:]
	}
	rest = strings.TrimSpace(rest)
	if rest == "" || strings.ContainsAny(rest, `"'`) || len(trailerWords(rest)) < 2 {
		return "", false
	}
	return rest, true
}

// trailerWord is one word of a Proves: value; quoted: it was a quoted
// string, read whole.
type trailerWord struct {
	text   string
	quoted bool
}

// trailerWords splits a Proves: value on spaces, tabs, commas and
// semicolons. A word that starts with " or ' runs to the matching quote
// (an unclosed one to the end of the line); an empty quoted string is
// dropped.
func trailerWords(value string) []trailerWord {
	var out []trailerWord
	sep := func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == ';' }
	for rest := value; ; {
		rest = strings.TrimLeftFunc(rest, sep)
		if rest == "" {
			return out
		}
		if q := rest[0]; q == '"' || q == '\'' {
			text, after, _ := strings.Cut(rest[1:], string(q))
			if text = strings.TrimSpace(text); text != "" {
				out = append(out, trailerWord{text: text, quoted: true})
			}
			rest = after
			continue
		}
		end := strings.IndexFunc(rest, sep)
		if end < 0 {
			end = len(rest)
		}
		out = append(out, trailerWord{text: rest[:end]})
		rest = rest[end:]
	}
}

type commit struct {
	sha     string
	at      time.Time
	merge   bool
	parents []string
	subject string
	proves  []string
	refs    []string
	files   []string
}

// lastChange is the time of the newest commit that changed code: merging
// main into the branch, or a commit that only touches non-code files, doesn't
// make a tests: report stale.
func lastChange(commits []commit) (commit, bool) {
	for _, c := range commits {
		if !c.merge && !nonCodeOnly(c.files) {
			return c, true
		}
	}
	return commit{}, false
}

// nonCodeOnly reports whether every file is NonCode. No files is not.
func nonCodeOnly(files []string) bool {
	for _, f := range files {
		if !NonCode(f) {
			return false
		}
	}
	return len(files) > 0
}

// nonCodeDirs hold files no test reads: docs, playtest sessions (run by the
// playtest runner, not go test), guided check scripts and the tracker's notes.
var nonCodeDirs = []string{"docs/", "playtest/sessions/", "scripts/checks/", "issues/", "retros/", "sessions/"}

// NonCode reports whether a change to path can't change a test's result: a
// file under nonCodeDirs, a Markdown file or a CHANGELOG, in any folder.
// Other non-Go files (templates, static assets, testdata, embedded YAML) can.
func NonCode(file string) bool {
	for _, d := range nonCodeDirs {
		if strings.HasPrefix(file, d) {
			return true
		}
	}
	return strings.EqualFold(path.Ext(file), ".md") || strings.HasPrefix(strings.ToUpper(path.Base(file)), "CHANGELOG")
}

// lastTestsComment is the time and text of the newest tests: comment.
func lastTestsComment(comments []tracker.Comment) (time.Time, string, bool) {
	var last time.Time
	var text string
	found := false
	for _, c := range comments {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Text)), "tests:") {
			continue
		}
		at, ok := tracker.CommentTime(c.Date)
		if !ok {
			continue
		}
		if !found || at.After(last) {
			last, text, found = at, c.Text, true
		}
	}
	return last, text, found
}

type stepVerdict struct {
	status  string
	session string
}

// latestSteps is each step's latest verdict (pass or fail) across runs; a
// pending or skipped result is not a verdict.
func latestSteps(runs []timeline.PlaytestRun) map[string]stepVerdict {
	out := map[string]stepVerdict{}
	for _, run := range runs { // oldest first
		for _, st := range run.Steps {
			if st.Status == "pass" || st.Status == "fail" {
				out[strings.ToUpper(st.ID)] = stepVerdict{status: st.Status, session: run.Session}
			}
		}
	}
	return out
}

// stepSessions maps each step id (upper case) in the runs to its session.
func stepSessions(runs []timeline.PlaytestRun) map[string]string {
	out := map[string]string{}
	for _, run := range runs {
		for _, st := range run.Steps {
			out[strings.ToUpper(st.ID)] = run.Session
		}
	}
	return out
}

// stepIDHint is the Fix for a trailer test word that is really a box or
// playtest step id ("Proves: AC1 TP4"): step ids are the issue's box ids, so
// the step proves the criterion through proves: in its session, not a
// trailer. "" when the link is not such a word.
func stepIDHint(issue *tracker.Issue, steps map[string]string, criterion string, l Link) string {
	if l.Kind != tracker.ProofTest || l.Source != SourceTrailer || !idShapeRe.MatchString(l.Ref) {
		return ""
	}
	id := strings.ToUpper(l.Ref)
	session, isStep := steps[id]
	if !isStep {
		if _, st := tracker.ResolveCheckboxRef(tracker.ListCheckboxes(issue.BodyRaw), id); st != tracker.RefFound {
			return ""
		}
	}
	where := "its playtest session"
	if session != "" {
		where = "the session " + session
	}
	return fmt.Sprintf("%s is a box or playtest step id, not a test: a trailer reads it as a test name. To prove %s with that step, add `proves: [%s]` to step %s in %s, or run: issue-cli prove %s %s --step %s",
		id, criterion, criterion, id, where, issue.Slug, criterion, id)
}

// currentSessionSteps maps each playtest session of the issue that has a
// session file (the issue's worktree first, then the checkout) to its step
// ids in upper case. A session without a file (archived, or another
// project's runner) is not in the map: its runs' ids can't be checked.
func currentSessionSteps(cache *timeline.Cache, root string, issue *tracker.Issue) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, s := range cache.PlaytestSessions(root, issue.Slug) {
		ids := map[string]bool{}
		for _, st := range s.Steps {
			ids[strings.ToUpper(strings.TrimSpace(st.ID))] = true
		}
		out[s.Session] = ids
	}
	return out
}

// staleStep is the check of a stale step link: an old run's step id the
// session no longer has.
func staleStep(l Link, ids map[string]bool) Check {
	have := make([]string, 0, len(ids))
	for id := range ids {
		have = append(have, id)
	}
	sort.Strings(have)
	return Check{State: "stale: " + l.From + " has no step " + l.Ref + " now (an old run's id)",
		Fix: "the session's steps are " + strings.Join(have, ", ") + "; put proves: on the step that now covers it and run the session again"}
}

type declared struct{ criterion, step, session string }

// declaredSteps lists each step → criterion pair the newest run of each
// session declares (newestSteps), once: a step retargeted from AC2 to AC6
// links AC6 only.
func declaredSteps(runs []timeline.PlaytestRun) []declared {
	var out []declared
	seen := map[string]bool{}
	for _, s := range newestSteps(runs) {
		for _, id := range s.step.Proves {
			key := strings.ToUpper(s.step.ID) + "|" + strings.ToUpper(id)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, declared{criterion: strings.ToUpper(strings.TrimSpace(id)), step: s.step.ID, session: s.session})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].step < out[j].step })
	return out
}

func git(root string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tracker.GitTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...).Output()
	return string(out), err
}

func unixTime(s string) time.Time {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(n, 0)
}
