package main

import (
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"gopkg.in/yaml.v3"
)

// A ux-test session's steps share one running scenario (the staged project
// and its board) instead of staging one per step and viewport. Each step
// still gets its own browser context, so cookies, storage and the page's
// own state never carry over.
//
// A board is in one of two states between steps: pristine (as staged), or
// "pristine plus one leading setup" (the state key below). A pristine board
// serves any step. A board in state P serves a step whose leading setup is
// P, action for action: the step skips those actions, which the board
// already ran (phone-fold's `post: yolo/on` on every step). Any other step
// gets a fresh board.
//
// A step's leading setup (prelude) is the run of post:, write:, cli: and
// tmux: actions its actions start with (its from: chain included). A step
// hands its board on only when nothing after the prelude may have changed
// it; otherwise the board is stopped. It may have, when:
//   - a post:, write:, upload:, cli: or tmux: action comes after the
//     prelude, or the step has a cli: check;
//   - its page sent the board anything but GET, HEAD or OPTIONS (a button
//     that posts, a form, a drag);
//   - a file under the scenario's root differs from the step's baseline:
//     when it got the board, or right after its prelude ran (name, size,
//     mode or modification time; unprinted aside);
//   - it failed, or its board is older than sharedBoardMaxAge.
//
// What can't be shared is still cheaper than staging in line: when the
// next step won't be able to use the board this step leaves (by its
// actions, before it runs), the next board is staged in the background
// while it runs (the spare), and a board that is done stops in the
// background too.

// sharedBoardMaxAge bounds how long one staged board serves steps, so a
// session's later steps never see a board, or a setup, much older than a
// fresh one would be (uptime, "on since N s" on the page).
const sharedBoardMaxAge = 60 * time.Second

// changingActions change the scenario on purpose.
var changingActions = map[string]bool{"post": true, "write": true, "upload": true, "cli": true, "tmux": true}

// preludeActions may make up a step's leading setup: runner-side changes
// (upload needs the page, so it never does).
var preludeActions = map[string]bool{"post": true, "write": true, "cli": true, "tmux": true}

// prelude is st's leading setup: how many of its actions (its from: chain
// included) it is, its key (each action's kind and argument, "" for none),
// and the first change after it, nil when the step changes nothing else (a
// cli check counts: its issue-cli call writes the project's clilog, which
// the fingerprint leaves out).
func prelude(s *Session, st *Step) (n int, key string, after *Action) {
	acts := append(chain(s, st), st.act...)
	var parts []string
	for n < len(acts) && preludeActions[acts[n].Kind] {
		arg := ""
		if acts[n].Arg != nil {
			if b, err := yaml.Marshal(acts[n].Arg); err == nil {
				arg = string(b)
			}
		}
		parts = append(parts, acts[n].Kind+"\x00"+arg)
		n++
	}
	for _, a := range acts[n:] {
		if changingActions[a.Kind] {
			return n, strings.Join(parts, "\x01"), &a
		}
	}
	for _, c := range st.checks {
		if c.Kind == "cli" {
			return n, strings.Join(parts, "\x01"), &Action{Kind: "cli", Line: c.Line}
		}
	}
	return n, strings.Join(parts, "\x01"), nil
}

// leaves is the state the board is in after st, run on a board in state
// from, when nothing else changes it; ok is false when st can't hand its
// board on whatever happens.
func leaves(s *Session, st *Step, from string) (state string, ok bool) {
	_, key, after := prelude(s, st)
	if after != nil {
		return "", false
	}
	if key == "" {
		return from, true
	}
	return key, true
}

// serves says a board in state can run st: pristine runs anything, a state
// runs the steps that start with that very setup.
func serves(state string, s *Session, st *Step) bool {
	if state == "" {
		return true
	}
	_, key, _ := prelude(s, st)
	return key == state
}

// spareBoard is a board being staged in the background for the next step.
type spareBoard struct {
	session string
	log     *switchLog
	done    chan struct{}
	sc      *Scenario
	err     error
}

// sharedBoard is the session's board between steps.
type sharedBoard struct {
	sc      *Scenario
	session string // the session it was staged for
	fresh   bool   // -fresh: it serves one step
	keep    bool   // -keep: a stopped board leaves its folder
	log     *switchLog
	print   fingerprint // the scenario's files at the step's baseline
	started time.Time
	// state is the leading setup the board has run ("" pristine); next is
	// the state the current step is putting it in.
	state, next string
	spare       *spareBoard
	// stopping waits for the boards stopping in the background.
	stopping sync.WaitGroup
	// Started and Reused count stagings and reuses, for the run's summary
	// line and the tests.
	Started, Reused int
}

// take returns a board for step st: the shared one when its state serves
// st, the spare staged while the last step ran, or a fresh one staged now;
// skip is how many of st's leading actions the board already ran. log is
// the step's log; the board's output goes there until the next take. next
// is the session's next step run's step, nil after the last.
func (b *sharedBoard) take(r *Runner, bins *Binaries, s *Session, st *Step, log io.Writer, next *Step) (sc *Scenario, skip int, err error) {
	b.fresh, b.keep = r.Fresh, r.Keep
	n, _, _ := prelude(s, st)
	if b.sc != nil && !b.fresh && b.session == s.Name && time.Since(b.started) < sharedBoardMaxAge && serves(b.state, s, st) {
		b.log.set(log)
		b.Reused++
		fmt.Fprintf(log, "shared board: reusing the scenario an earlier step left unchanged (staged %s ago)\n", time.Since(b.started).Round(time.Millisecond))
		if b.state != "" {
			skip = n
			fmt.Fprintf(log, "shared board: it already ran this step's first %d action(s), the same setup as the step before: skipped\n", n)
		}
		b.baseline(log)
		b.planSpare(r, bins, s, st, next)
		return b.sc, skip, nil
	}
	b.retire()
	var sl *switchLog
	if sp := b.spare; sp != nil && sp.session == s.Name {
		b.spare = nil
		<-sp.done
		if sp.err == nil {
			sc, sl = sp.sc, sp.log
			sl.set(log)
			fmt.Fprintf(log, "shared board: staged in the background while the last step ran\n")
		} else {
			fmt.Fprintf(log, "shared board: the spare failed to stage (%v): staging again\n", sp.err)
		}
	}
	b.dropSpare()
	if sc == nil {
		sl = &switchLog{w: log}
		if sc, err = StartScenario(r.ScenarioDir, s.Scenario, bins, sl); err != nil {
			return nil, 0, err
		}
	}
	b.sc, b.session, b.log, b.started, b.state = sc, s.Name, sl, time.Now(), ""
	b.Started++
	b.baseline(log)
	b.planSpare(r, bins, s, st, next)
	return sc, 0, nil
}

// planSpare notes the state st will leave and, when the next step can't
// run on it, stages the next board in the background meanwhile.
func (b *sharedBoard) planSpare(r *Runner, bins *Binaries, s *Session, st, next *Step) {
	state, ok := leaves(s, st, b.state)
	b.next = state
	if next == nil || b.fresh || b.spare != nil {
		return
	}
	if !ok || !serves(state, s, next) {
		b.stageSpare(r, bins, s)
	}
}

// afterPrelude moves the step's baseline past its leading setup, which
// the step ran on a pristine board: the setup's own changes are the state
// the board hands on, not changes the step made.
func (b *sharedBoard) afterPrelude(log io.Writer) {
	if b.sc != nil && !b.fresh {
		b.baseline(log)
	}
}

// baseline notes the scenario's files as the step's starting point.
func (b *sharedBoard) baseline(log io.Writer) {
	var err error
	if b.print, err = b.sc.fingerprint(); err != nil {
		b.print = nil
		fmt.Fprintf(log, "shared board: no fingerprint (%v): this board serves one step\n", err)
	}
}

// stageSpare starts staging s's scenario in the background.
func (b *sharedBoard) stageSpare(r *Runner, bins *Binaries, s *Session) {
	sp := &spareBoard{session: s.Name, log: &switchLog{}, done: make(chan struct{})}
	b.spare = sp
	go func() {
		defer close(sp.done)
		sp.sc, sp.err = StartScenario(r.ScenarioDir, s.Scenario, bins, sp.log)
	}()
}

// give takes the board back after step st: it stays shared only when the
// step changed nothing past its leading setup.
func (b *sharedBoard) give(sc *Scenario, st *Step, s *Session, vr *ViewportResult, probe *requestProbe, log io.Writer) {
	if b.sc != sc {
		return
	}
	why := b.changedBy(s, st, vr, probe)
	if why == "" {
		b.state = b.next
		return
	}
	fmt.Fprintf(log, "shared board: not shared on: %s\n", why)
	b.retire()
}

// changedBy says why the step may have changed the board past its leading
// setup, "" when it didn't.
func (b *sharedBoard) changedBy(s *Session, st *Step, vr *ViewportResult, probe *requestProbe) string {
	if b.fresh {
		return "-fresh"
	}
	if vr.Status == StatusFail {
		return "the step failed"
	}
	if b.print == nil {
		return "no fingerprint"
	}
	if _, _, a := prelude(s, st); a != nil {
		return fmt.Sprintf("the step runs %s: (line %d)", a.Kind, a.Line)
	}
	if probe != nil {
		if m := probe.wait(); m != "" {
			return "the page sent " + m
		}
	}
	print, err := b.sc.fingerprint()
	if err != nil {
		return fmt.Sprintf("no fingerprint (%v)", err)
	}
	if d := b.print.diff(print); d != "" {
		return "files under the scenario changed: " + d
	}
	if time.Since(b.started) >= sharedBoardMaxAge {
		return fmt.Sprintf("the board is %s old", sharedBoardMaxAge)
	}
	return ""
}

// retire stops the current board in the background (in line with -fresh).
func (b *sharedBoard) retire() {
	if b.sc == nil {
		return
	}
	sc, keep := b.sc, b.keep
	b.sc, b.log, b.print, b.state, b.next = nil, nil, nil, "", ""
	if b.fresh {
		// -fresh is the old way all through: stage, run, stop, in line.
		sc.Stop(keep)
		return
	}
	b.stopping.Add(1)
	go func() {
		defer b.stopping.Done()
		sc.Stop(keep)
	}()
}

// dropSpare stops a spare no step will take.
func (b *sharedBoard) dropSpare() {
	sp := b.spare
	if sp == nil {
		return
	}
	b.spare = nil
	keep := b.keep
	b.stopping.Add(1)
	go func() {
		defer b.stopping.Done()
		<-sp.done
		if sp.sc != nil {
			sp.sc.Stop(keep)
		}
	}()
}

// close stops every board the session started and waits for them.
func (b *sharedBoard) close() {
	b.retire()
	b.dropSpare()
	b.stopping.Wait()
}

// unprinted are left out of the fingerprint: the board writes them by
// itself soon after it starts, whatever the steps do, so a step on a fresh
// board already races them. A dir marked true is left out with all it
// holds; false leaves out only the dir's own entry.
//   - proj/.health: the daily health snapshot (viewer.healthDaily).
//   - proj/.agent-logs/clilog.jsonl: the start-up stats warm-up's
//     `issue-cli telemetry report` call (viewer.warmStats). A step's own
//     issue-cli calls still count: a cli: action or check stops the
//     sharing by itself (prelude), or it is a leading setup the next
//     step repeats.
//   - proj/.git/issue-cli-gitcache.jsonl: issue-cli's cache of git answers
//     keyed by commit sha (tracker/gitcache.go), whose output never
//     changes: warm or cold, a page reads the same.
//   - state/ai-workflow-engine/machine/cli-startup: the daily snapshot's
//     cli family makes and removes its run folder there
//     (health.CLIStartupDir; the scenario's XDG_STATE_HOME is <root>/state).
//     machine/'s own entry is left out too, as the family may make it;
//     the files beside cli-startup (clean.json) still count.
var unprinted = map[string]bool{
	"proj/.git/issue-cli-gitcache.jsonl":           false,
	"proj/.health":                                 true,
	"proj/.agent-logs":                             false,
	"proj/.agent-logs/.gitignore":                  false,
	"proj/.agent-logs/clilog.jsonl":                false,
	"proj/.agent-logs/clilog.jsonl.lock":           false,
	"state/ai-workflow-engine/machine":             false,
	"state/ai-workflow-engine/machine/cli-startup": true,
}

// fingerprint is the name, mode, size and modification time of every file
// under the scenario's root, the tmux socket dir aside (a socket's times
// move as tmux runs), by path.
type fingerprint map[string]string

func (s *Scenario) fingerprint() (fingerprint, error) {
	fp := fingerprint{}
	tmux := s.TmuxDir()
	err := filepath.WalkDir(s.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(s.Root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() && (p == tmux || unprinted[rel]) {
			return filepath.SkipDir
		}
		if _, skip := unprinted[rel]; skip {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		size, mt := info.Size(), info.ModTime().UnixNano()
		if d.IsDir() {
			// A dir's size and time move with every file made and removed
			// in it, which the files' own entries already say.
			size, mt = 0, 0
		}
		fp[rel] = fmt.Sprintf("%o %d %d", info.Mode(), size, mt)
		return nil
	})
	return fp, err
}

// diff names up to three paths that differ between fp and now, "" when
// none does.
func (fp fingerprint) diff(now fingerprint) string {
	var changed []string
	for p, v := range now {
		if fp[p] != v {
			changed = append(changed, p)
		}
	}
	for p := range fp {
		if _, ok := now[p]; !ok {
			changed = append(changed, p+" (gone)")
		}
	}
	if len(changed) == 0 {
		return ""
	}
	sort.Strings(changed)
	if len(changed) > 3 {
		changed = append(changed[:3], fmt.Sprintf("and %d more", len(changed)-3))
	}
	return strings.Join(changed, ", ")
}

// switchLog is the shared board's output: it goes to the log of the step
// using the board. A write never fails, so a closed step log can't stop
// the copy from the board's pipe (a full pipe would hang the board).
type switchLog struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *switchLog) set(w io.Writer) {
	l.mu.Lock()
	l.w = w
	l.mu.Unlock()
}

func (l *switchLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.w != nil {
		_, _ = l.w.Write(p)
	}
	return len(p), nil
}

// requestProbe notes the first request a page sends its board that may
// change it: any method but GET, HEAD and OPTIONS.
type requestProbe struct {
	done chan struct{}
	mu   sync.Mutex
	seen string
}

// watchRequests starts watching pg's requests to base; it stops when the
// page closes.
func watchRequests(pg *Page, base string) *requestProbe {
	p := &requestProbe{done: make(chan struct{})}
	events := chromedp.Events(pg.ctx, network.RequestWillBeSent)
	go func() {
		defer close(p.done)
		for ev, err := range events {
			if err != nil {
				return
			}
			if ev.Request == nil || !strings.HasPrefix(ev.Request.URL, base+"/") {
				continue
			}
			switch strings.ToUpper(ev.Request.Method) {
			case "GET", "HEAD", "OPTIONS":
				continue
			}
			p.mu.Lock()
			if p.seen == "" {
				p.seen = ev.Request.Method + " " + strings.TrimPrefix(ev.Request.URL, base)
			}
			p.mu.Unlock()
		}
	}()
	return p
}

// wait returns the first changing request, once the page has closed (or
// after a second, should its events not end).
func (p *requestProbe) wait() string {
	select {
	case <-p.done:
	case <-time.After(time.Second):
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen
}
