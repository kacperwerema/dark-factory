package spend

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// spend --turns: each issue's worker turns split by what caused them. A
// turn is one assistant message (one API call, each message id once); its
// cause is the first that fits:
//
//   - transition: a shell call running issue-cli … transition (Refused
//     counts those whose tool result is an error: the gate refused);
//   - validate: a shell call running make validate, or reading its log;
//   - read: one Read call, or one cat/head/tail/nl/sed -n of one file;
//   - red round: any other turn while one of the issue's checks is red
//     (from a red result in its rounds to that check's next green);
//   - edit: an Edit or Write call, or a shell patch (a python or cat
//     heredoc, sed -i, gofmt -w, perl -pi);
//   - run: go test/vet/build/run, make (not validate), gofmt;
//   - git: a git call;
//   - issue-cli read: an issue-cli call that only reads (show, checklist,
//     memory, ref, codemap, affected, comments, …);
//   - explore: Grep or Glob, or a shell search or listing (grep -r, ls,
//     find, a read of several files, sed -n, wc, …);
//   - text only: a turn with no tool call;
//   - rest.
//
// A turn with several calls takes the first of its calls' causes in that
// order (red round aside).
//
// Every turn re-reads the whole context, so a cause's Context is what its
// turns read. A command's text is read only to pick the cause: it is never
// kept, printed or written.

// Turn causes.
const (
	CauseTransition = "transition"
	CauseValidate   = "validate"
	CauseRead       = "read"
	CauseRedRound   = "red_round"
	CauseEdit       = "edit"
	CauseRun        = "run"
	CauseGit        = "git"
	CauseIssueRead  = "issue_cli_read"
	CauseExplore    = "explore"
	CauseTextOnly   = "text_only"
	CauseRest       = "rest"
)

// Causes are the causes in the order they are tried and shown. Red round
// takes any turn after read that falls in a red span.
var Causes = []string{CauseTransition, CauseValidate, CauseRead, CauseRedRound,
	CauseEdit, CauseRun, CauseGit, CauseIssueRead, CauseExplore, CauseTextOnly, CauseRest}

// CauseCount is one cause's turns and the context they read.
type CauseCount struct {
	Turns int `json:"turns"`
	// Context is input + cache read + cache write of those turns.
	Context int64 `json:"context_tokens"`
}

// IssueTurns is one issue's worker turns by cause in the window.
type IssueTurns struct {
	Slug     string `json:"slug"`
	Type     string `json:"type,omitempty"`
	Sessions int    `json:"sessions"`
	Turns    int    `json:"turns"`
	Context  int64  `json:"context_tokens"`
	// By is per cause (Causes); Refused are the transition calls refused.
	By      map[string]CauseCount `json:"by_cause"`
	Refused int                   `json:"transitions_refused"`
	// RedRounds is how many red rounds started in the window: the issue's
	// recorded rounds (reds of one check at one head are one round) and its
	// sessions' red make validate runs (a red verdict up to the next green).
	RedRounds int `json:"red_rounds"`
	// DryRuns are the transition calls with --dry-run: a turn the real
	// call would have spent on the same check.
	DryRuns int `json:"dry_runs"`
	// FollowOnReads are read turns straight after another read turn of the
	// same session: a one-file read that could have gone with the one
	// before it.
	FollowOnReads int `json:"follow_on_reads"`
	// FollowOnExplore are explore, git and issue-cli read turns of one
	// call straight after another read-only turn of one call (read,
	// explore, git, issue-cli read) of the same session; FollowOnExploreContext
	// is what they read.
	FollowOnExplore        int   `json:"follow_on_explore"`
	FollowOnExploreContext int64 `json:"follow_on_explore_context_tokens"`
	// FollowOnReadOnly are turns of one read-only call (ReadOnlyCall: a
	// Read, Grep or Glob, or a shell call of greps, ls, sed -n, cat,
	// read-only git or issue-cli) straight after another such turn of the
	// same session, and FollowOnReadOnlyContext the context they read: the
	// turns one message of parallel calls or one command would have saved.
	FollowOnReadOnly        int   `json:"follow_on_read_only"`
	FollowOnReadOnlyContext int64 `json:"follow_on_read_only_context_tokens"`
	// FollowOnRuns is how long the chains of those turns ran: each
	// maximal run of one-call read-only turns in a row in a session, two
	// or more long, counted by its length (RunBuckets: "2", "3", "4",
	// "5+"). A run of 2 is one follow-on turn; the read nudge fires on it,
	// so runs of 3 and more are the turns it did not stop.
	FollowOnRuns map[string]int `json:"follow_on_runs"`
}

// RunBuckets are FollowOnRuns' keys, shortest run first.
var RunBuckets = []string{"2", "3", "4", "5+"}

// runBucket is the FollowOnRuns key of a run n turns long, "" under 2.
func runBucket(n int) string {
	switch {
	case n < 2:
		return ""
	case n >= 5:
		return "5+"
	}
	return strconv.Itoa(n)
}

// TurnsReport is spend --turns.
type TurnsReport struct {
	Since   time.Time    `json:"since"`
	Until   time.Time    `json:"until"`
	Project string       `json:"project"`
	Issues  []IssueTurns `json:"issues"`
	Total   IssueTurns   `json:"total"`
}

// LoadTurns reads the window for p's issues (only slug's when not "").
func LoadTurns(p *tracker.Project, issues []*tracker.Issue, slug string, since, until time.Time, opt Options) *TurnsReport {
	if opt.ProjectsDir == "" {
		opt.ProjectsDir = DefaultProjectsDir()
	}
	rep := &TurnsReport{Since: since, Until: until, Project: p.Slug, Total: IssueTurns{Slug: "all", By: map[string]CauseCount{}, FollowOnRuns: map[string]int{}}}
	pk := newProjKinds(p, issues)
	// The project folder's sessions named for an issue's worker are its too.
	named := map[string][]string{}
	for _, folder := range bench.TranscriptFolders(opt.ProjectsDir, p.Root()) {
		for top := range bench.SessionFiles(folder) {
			st, err := os.Stat(top)
			if err != nil || st.ModTime().Before(since) {
				continue
			}
			if o, ok := pk.names[readFile(top, st).agent]; ok && o.kind == KindWorker && o.issue != nil {
				named[o.issue.Slug] = append(named[o.issue.Slug], top)
			}
		}
	}
	for _, is := range issues {
		if slug != "" && is.Slug != slug {
			continue
		}
		var files []string
		for _, folder := range bench.TranscriptFolders(opt.ProjectsDir, filepath.Join(p.Root(), ".worktrees", is.Slug)) {
			for top := range bench.SessionFiles(folder) {
				st, err := os.Stat(top)
				if err != nil || st.ModTime().Before(since) {
					continue
				}
				// A truncated folder name can match another issue's
				// worktree: a session named for another worker is not this
				// one's.
				if o, ok := pk.names[readFile(top, st).agent]; ok && o.issue != nil && o.issue.Slug != is.Slug {
					continue
				}
				if name := readFile(top, st).agent; name != "" && !strings.HasPrefix(name, "agent-") {
					continue // a critic, a post-mortem: not the worker's turns
				}
				files = append(files, top)
			}
		}
		files = append(files, named[is.Slug]...)
		if len(files) == 0 {
			continue
		}
		it := issueTurns(is, files, since, until)
		if it.Turns == 0 {
			continue
		}
		rep.Issues = append(rep.Issues, it)
		rep.Total.Sessions += it.Sessions
		rep.Total.Turns += it.Turns
		rep.Total.Context += it.Context
		rep.Total.Refused += it.Refused
		rep.Total.RedRounds += it.RedRounds
		rep.Total.DryRuns += it.DryRuns
		rep.Total.FollowOnReads += it.FollowOnReads
		rep.Total.FollowOnExplore += it.FollowOnExplore
		rep.Total.FollowOnExploreContext += it.FollowOnExploreContext
		rep.Total.FollowOnReadOnly += it.FollowOnReadOnly
		rep.Total.FollowOnReadOnlyContext += it.FollowOnReadOnlyContext
		for b, n := range it.FollowOnRuns {
			rep.Total.FollowOnRuns[b] += n
		}
		for c, n := range it.By {
			t := rep.Total.By[c]
			t.Turns += n.Turns
			t.Context += n.Context
			rep.Total.By[c] = t
		}
	}
	sort.Slice(rep.Issues, func(i, j int) bool {
		if rep.Issues[i].Turns != rep.Issues[j].Turns {
			return rep.Issues[i].Turns > rep.Issues[j].Turns
		}
		return rep.Issues[i].Slug < rep.Issues[j].Slug
	})
	return rep
}

// window is a span a check was red: [from, to); to zero is still red.
type window struct{ from, to time.Time }

func redWindows(rounds []tracker.RoundResult) (ws []window, count int) {
	rs := append([]tracker.RoundResult(nil), rounds...)
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].At.Before(rs[j].At) })
	open := map[string]time.Time{}
	counted := map[string]bool{}
	for _, r := range rs {
		if r.Red {
			if key := r.Check + "@" + r.Head; !counted[key] {
				counted[key] = true
				count++
			}
			if _, ok := open[r.Check]; !ok {
				open[r.Check] = r.At
			}
			continue
		}
		if from, ok := open[r.Check]; ok {
			ws = append(ws, window{from, r.At})
			delete(open, r.Check)
		}
	}
	for _, from := range open {
		ws = append(ws, window{from: from})
	}
	return ws, count
}

// verdictWindows are the spans a session's make validate was red: from a
// red verdict to the next green one (or the session's end).
func verdictWindows(vs []verdict) []window {
	var out []window
	var from time.Time
	for _, v := range vs {
		switch {
		case v.red && from.IsZero():
			from = v.at
		case !v.red && !from.IsZero():
			out = append(out, window{from, v.at})
			from = time.Time{}
		}
	}
	if !from.IsZero() {
		out = append(out, window{from: from})
	}
	return out
}

func inRed(ws []window, t time.Time) bool {
	for _, w := range ws {
		if !t.Before(w.from) && (w.to.IsZero() || t.Before(w.to)) {
			return true
		}
	}
	return false
}

func issueTurns(is *tracker.Issue, files []string, since, until time.Time) IssueTurns {
	it := IssueTurns{Slug: is.Slug, Type: is.Type, By: map[string]CauseCount{}, FollowOnRuns: map[string]int{}}
	var ws []window
	if st, err := tracker.LoadStats(is.FilePath); err == nil {
		ws, _ = redWindows(st.Rounds)
		var inWin []tracker.RoundResult
		for _, r := range st.Rounds {
			if !r.At.Before(since) && !r.At.After(until) {
				inWin = append(inWin, r)
			}
		}
		_, it.RedRounds = redWindows(inWin)
	}
	seen := map[string]bool{}
	sort.Strings(files)
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		counted := false
		tr := readTurns(f, st)
		vws := verdictWindows(tr.reds)
		for _, w := range vws {
			if !w.from.Before(since) && !w.from.After(until) {
				it.RedRounds++
			}
		}
		fileWs := append(append([]window(nil), ws...), vws...)
		prevRead, prevReadOnly, prevLook := false, false, false
		run := 0 // one-call read-only turns in a row so far
		endRun := func() {
			if b := runBucket(run); b != "" {
				it.FollowOnRuns[b]++
			}
			run = 0
		}
		for _, tn := range tr.turns {
			if tn.id != "" && seen[tn.id] {
				continue
			}
			seen[tn.id] = true
			if tn.at.Before(since) || tn.at.After(until) {
				continue
			}
			counted = true
			if tn.cause == CauseRead && prevRead {
				it.FollowOnReads++
			}
			prevRead = tn.cause == CauseRead
			readOnly := tn.calls == 1 && readOnlyCause(tn.cause)
			if readOnly && prevReadOnly && tn.cause != CauseRead {
				it.FollowOnExplore++
				it.FollowOnExploreContext += tn.context
			}
			prevReadOnly = readOnly
			look := tn.calls == 1 && tn.looks
			if look && prevLook {
				it.FollowOnReadOnly++
				it.FollowOnReadOnlyContext += tn.context
			}
			if look {
				run++
			} else {
				endRun()
			}
			prevLook = look
			it.DryRuns += tn.dryRuns
			cause := tn.cause
			if rank(cause) > rank(CauseRedRound) && inRed(fileWs, tn.at) {
				cause = CauseRedRound
			}
			c := it.By[cause]
			c.Turns++
			c.Context += tn.context
			it.By[cause] = c
			it.Turns++
			it.Context += tn.context
			if tn.refused {
				it.Refused++
			}
		}
		endRun()
		if counted {
			it.Sessions++
		}
	}
	return it
}

// turn is one assistant message: numbers and its cause, no text.
type turn struct {
	id      string
	at      time.Time
	context int64
	cause   string
	refused bool
	// dryRuns are its transition calls with --dry-run.
	dryRuns int
	// calls are its tool calls; looks is whether each only reads
	// (ReadOnlyCall).
	calls int
	looks bool
}

type turnsRead struct {
	size  int64
	mod   time.Time
	turns []turn
	// reds are the validate verdicts its tool results printed: red
	// (validate: FAIL, red so far) or green (validate: PASS).
	reds []verdict
}

// verdict is one validate verdict seen in a tool result.
type verdict struct {
	at  time.Time
	red bool
}

var (
	turnsMu    sync.Mutex
	turnsCache = map[string]*turnsRead{}
)

// readTurns is a transcript's turns with their causes, cached until the
// file changes.
func readTurns(path string, st os.FileInfo) *turnsRead {
	turnsMu.Lock()
	if c := turnsCache[path]; c != nil && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		turnsMu.Unlock()
		return c
	}
	turnsMu.Unlock()
	tr := &turnsRead{size: st.Size(), mod: st.ModTime()}
	tr.turns, tr.reds = scanTurns(path)
	turnsMu.Lock()
	turnsCache[path] = tr
	turnsMu.Unlock()
	return tr
}

func scanTurns(path string) ([]turn, []verdict) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	var reds []verdict
	defer f.Close()
	var order []string
	byID := map[string]*turn{}
	// transitionCall is each transition tool call's turn, by tool use id,
	// until its result says whether it was refused.
	transitionCall := map[string]*turn{}
	anon := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var line struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Message   struct {
				ID      string          `json:"id"`
				Usage   *usage          `json:"usage"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		b := sc.Bytes()
		if json.Unmarshal(b, &line) != nil || (line.Type != "assistant" && line.Type != "user") {
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Result    json.RawMessage `json:"content"`
			Input     struct {
				Command  string `json:"command"`
				FilePath string `json:"file_path"`
			} `json:"input"`
		}
		_ = json.Unmarshal(line.Message.Content, &blocks)
		if line.Type == "user" {
			for _, bl := range blocks {
				if bl.Type != "tool_result" {
					continue
				}
				text := resultText(bl.Result)
				if tn := transitionCall[bl.ToolUseID]; tn != nil && (bl.IsError || refusedText(text)) {
					tn.refused = true
				}
				if red, ok := validateVerdict(text); ok {
					if at, err := time.Parse(time.RFC3339Nano, line.Timestamp); err == nil {
						reds = append(reds, verdict{at: at, red: red})
					}
				}
			}
			continue
		}
		id := line.Message.ID
		if id == "" {
			anon++
			id = "\x00" + strconv.Itoa(anon)
		}
		tn := byID[id]
		if tn == nil {
			tn = &turn{id: line.Message.ID, cause: CauseRest, looks: true}
			if at, err := time.Parse(time.RFC3339Nano, line.Timestamp); err == nil {
				tn.at = at
			}
			byID[id] = tn
			order = append(order, id)
		}
		if u := line.Message.Usage; u != nil && tn.context == 0 {
			tn.context = u.Input + u.CacheRead + u.CacheWrite
		}
		for _, bl := range blocks {
			if bl.Type != "tool_use" {
				continue
			}
			tn.calls++
			if !ReadOnlyCall(bl.Name, bl.Input.Command) {
				tn.looks = false
			}
			c := toolCause(bl.Name, bl.Input.Command)
			if rank(c) < rank(tn.cause) {
				tn.cause = c
			}
			if c == CauseTransition {
				transitionCall[bl.ID] = tn
				if dryRunRe.MatchString(bl.Input.Command) {
					tn.dryRuns++
				}
			}
		}
	}
	out := make([]turn, 0, len(order))
	for _, id := range order {
		if tn := byID[id]; !tn.at.IsZero() {
			if tn.calls == 0 {
				tn.cause = CauseTextOnly
			}
			out = append(out, *tn)
		}
	}
	return out, reds
}

// resultText is a tool result's text, held only while its answers are
// read (refused, a validate verdict).
func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// refusedText reports whether a transition call's result says it was
// refused (a pipe often hides the exit code).
func refusedText(text string) bool {
	return strings.Contains(text, "failed to transition") || strings.Contains(text, "Error: ")
}

// validateVerdict is the last make validate verdict a result prints: red
// for "validate: FAIL" or "validate: red so far", green for "validate:
// PASS"; ok is false when it prints none.
func validateVerdict(text string) (red, ok bool) {
	i := strings.LastIndex(text, "validate: ")
	for i >= 0 {
		rest := text[i+len("validate: "):]
		switch {
		case strings.HasPrefix(rest, "PASS"):
			return false, true
		case strings.HasPrefix(rest, "FAIL"), strings.HasPrefix(rest, "red so far"):
			return true, true
		}
		i = strings.LastIndex(text[:i], "validate: ")
	}
	return false, false
}

type usage struct {
	Input      int64 `json:"input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

func rank(c string) int {
	for i, x := range Causes {
		if x == c {
			return i
		}
	}
	return len(Causes)
}

var (
	transitionRe = regexp.MustCompile(`(^|[\s;&|(/])issue-cli\b[^;&|\n]*\stransition\b`)
	dryRunRe     = regexp.MustCompile(`(^|[\s;&|(/])issue-cli\b[^;&|\n]*\stransition\b[^;&|\n]*\s--dry-run\b`)
	validateRe   = regexp.MustCompile(`\bmake\b[^;&|\n]*\bvalidate\b|\b(tail|cat|grep|head|rg|wc)\b[^;&|\n]*validate[^\s;&|]*\.(log|txt|out)\b`)
)

// toolCause is the cause of one tool call: Bash's by its command, the
// other tools by their name.
func toolCause(name, command string) string {
	switch name {
	case "Read":
		return CauseRead
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		return CauseEdit
	case "Grep", "Glob", "LS":
		return CauseExplore
	case "Bash":
	default:
		return CauseRest
	}
	switch {
	case transitionRe.MatchString(command):
		return CauseTransition
	case validateRe.MatchString(command):
		return CauseValidate
	case singleFileRead(command):
		return CauseRead
	}
	return shellCause(command)
}

// CauseLabel is how a cause shows in text.
func CauseLabel(c string) string {
	if c == CauseIssueRead {
		return "issue-cli read"
	}
	return strings.ReplaceAll(c, "_", " ")
}

// readOnlyCause reports whether a cause's calls only read: a turn of one
// of them straight after another could have gone with it.
func readOnlyCause(c string) bool {
	return c == CauseRead || c == CauseExplore || c == CauseGit || c == CauseIssueRead
}

var (
	// shellLeadRe is what goes before the command proper: cd <dir> and
	// mem-guard check chains, rtk (proxy), variable assignments.
	shellLeadRe = regexp.MustCompile(`^(\s*(cd\s+[^;&|\n]+|mem-guard\s+check)\s*(&&|;)\s*)+`)
	rtkRe       = regexp.MustCompile(`^rtk(\s+proxy)?\s+`)
	assignRe    = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*=("[^"]*"|'[^']*'|\S*)\s+)+`)
	patchRe     = regexp.MustCompile(`python3?(\s+-I)?\s+-\s*<<|\bcat\s+>>?\s*\S+\s*<<|\bsed\s+-i\b|\bgofmt\s+(-\S+\s+)*-w\b|\bperl\s+-p?i|\btee\s+(-a\s+)?\S+\s*<<|<<-?\s*'?"?EOF'?"?\s*>`)
	issueCLIRe  = regexp.MustCompile(`^(\S*/)?issue-cli((\s+--?[A-Za-z][\w-]*(=\S+)?)(\s+[^-\s]\S*)?)*?\s+([a-z][a-z-]*)`)
	runRe       = regexp.MustCompile(`^(go\s+(test|vet|build|run|generate|mod)\b|make\b|gofmt\b|/usr/bin/time\b|time\s+go\b)`)
	gitRe       = regexp.MustCompile(`^(/usr/bin/)?git\b`)
	exploreRe   = regexp.MustCompile(`^(/usr/bin/|/bin/)?(grep|rg|find|ls|tree|wc|which|pwd|stat|du|sed|cat|head|tail|nl|awk|jq|diff|sort|file|echo|printf|test|\[)(\s|$)`)
)

// issueReads are the issue-cli commands that only print.
var issueReads = map[string]bool{
	"show": true, "checklist": true, "memory": true, "ref": true, "codemap": true, "affected": true,
	"comments": true, "decisions": true, "rounds": true, "ci": true, "list": true, "trace": true,
	"process": true, "status": true, "search": true, "spend": true, "stats": true, "history": true,
}

// shellCause is a shell command's cause past transition, validate and
// read, by its first command (after cd, mem-guard check, rtk and variable
// assignments); a patch anywhere in it is an edit.
func shellCause(command string) string {
	s := strings.TrimSpace(command)
	s = shellLeadRe.ReplaceAllString(s, "")
	s = rtkRe.ReplaceAllString(s, "")
	s = assignRe.ReplaceAllString(s, "")
	if patchRe.MatchString(s) {
		return CauseEdit
	}
	if m := issueCLIRe.FindStringSubmatch(s); m != nil {
		if issueReads[m[len(m)-1]] {
			return CauseIssueRead
		}
		return CauseRest
	}
	switch {
	case runRe.MatchString(s):
		return CauseRun
	case gitRe.MatchString(s):
		return CauseGit
	case exploreRe.MatchString(s):
		return CauseExplore
	}
	return CauseRest
}

// ResetTurnsCache drops the cached turn reads (tests).
func ResetTurnsCache() {
	turnsMu.Lock()
	turnsCache = map[string]*turnsRead{}
	turnsMu.Unlock()
}
