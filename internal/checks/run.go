package checks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/recent"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// IssueWorktree is the git worktree of the repository at root checked out on
// the issue's branch, work/<slug>, wherever it lives and whatever its folder
// is called, or "" when there is none. Workers keep a worktree even when the
// workflow declares none, and that is where their scripts are.
func IssueWorktree(root, slug string) string {
	if root == "" || slug == "" {
		return ""
	}
	path := Worktrees(root)["work/"+slug]
	if path == "" {
		return ""
	}
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// ScriptWorktrees are the linked worktrees of the repository at root (not
// root itself) holding a scripts/checks/*.sh whose header names slug, while
// root holds none: a script in the main checkout (merged, or a project that
// works without worktrees) is where the issue's checks are. A project may
// branch as it likes (<system>/<short> in .worktrees/<short>), so
// when there is no work/<slug> worktree, the issue's own scripts say where
// its work is. Sorted; nil when none.
func ScriptWorktrees(root, slug string) []string {
	if root == "" || slug == "" {
		return nil
	}
	h := scriptHomesOf(root)
	if h.main[slug] {
		return nil
	}
	return slices.Clone(h.trees[slug])
}

// ScriptsInMain reports whether the main checkout of the repository at root
// holds a script for slug.
func ScriptsInMain(root, slug string) bool {
	if root == "" || slug == "" {
		return false
	}
	return scriptHomesOf(root).main[slug]
}

// scriptHomes is which slugs the scripts of a repository name: in its main
// checkout, and per slug the linked worktrees (resolved, sorted) holding one.
type scriptHomes struct {
	main  map[string]bool
	trees map[string][]string
}

var recentHomes recent.Readings[string, scriptHomes]

// scriptHomesOf lists every worktree's scripts once, for every slug a pass
// asks about; in the viewer it stands for one page (recent.Keep).
func scriptHomesOf(root string) scriptHomes {
	return recentHomes.Get(root, func() scriptHomes {
		h := scriptHomes{main: map[string]bool{}, trees: map[string][]string{}}
		for _, f := range listScripts(root) {
			h.main[f.slug] = true
		}
		main := resolved(root)
		for _, w := range worktreeList(root) {
			p := resolved(w.Path)
			if p == main {
				continue
			}
			seen := map[string]bool{}
			for _, f := range listScripts(p) {
				if f.slug != "" && !seen[f.slug] {
					seen[f.slug] = true
					h.trees[f.slug] = append(h.trees[f.slug], p)
				}
			}
		}
		for _, trees := range h.trees {
			sort.Strings(trees)
		}
		return h
	})
}

// WorktreeFor is the issue's worktree when the workflow declares none: the
// one on work/<slug> (IssueWorktree), else the single worktree holding its
// scripts (ScriptWorktrees); "" when there is none or several.
func WorktreeFor(root, slug string) string {
	if wt := IssueWorktree(root, slug); wt != "" {
		return wt
	}
	if trees := ScriptWorktrees(root, slug); len(trees) == 1 {
		return trees[0]
	}
	return ""
}

// MergedInto names the main branch (tracker.MainBranch) of the repository
// at root when the worktree wt is a stale copy of it: its HEAD is already on
// that branch and it holds no uncommitted change. "" otherwise, also for a
// fresh worktree with a new script not yet committed: that one is in use.
func MergedInto(root, wt string) string {
	if root == "" || wt == "" || resolved(root) == resolved(wt) {
		return ""
	}
	main, err := tracker.MainBranch(root)
	if err != nil {
		return ""
	}
	mainSha := tracker.BranchHead(root, main)
	if mainSha == "" {
		return ""
	}
	head := worktreeHead(root, wt)
	if head == "" {
		return ""
	}
	if _, err := tracker.GitCached(root, "merge-base", "--is-ancestor", head, mainSha); err != nil {
		return ""
	}
	out, err := boundedOutput("git", "-C", wt, "status", "--porcelain")
	if err != nil || strings.TrimSpace(string(out)) != "" {
		return ""
	}
	return main
}

// worktreeHead is the commit the worktree wt has checked out, from the
// repository's branch heads while it is on a branch; "" when unreadable.
func worktreeHead(root, wt string) string {
	want := resolved(wt)
	for _, w := range worktreeList(root) {
		if w.Branch != "" && resolved(w.Path) == want {
			if sha := tracker.BranchHead(root, w.Branch); sha != "" {
				return sha
			}
		}
	}
	out, err := boundedOutput("git", "-C", wt, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// WorktreeHolding is the git worktree of the repository at root that holds
// dir, when that isn't root itself, or "". A slug with a space has no
// work/<slug> branch, so a worker on such an issue names its own: the
// worktree it runs check-script from is where its scripts are.
func WorktreeHolding(root, dir string) string {
	if root == "" || dir == "" {
		return ""
	}
	trees := worktreeList(root)
	root, dir = resolved(root), resolved(dir)
	best := ""
	for _, w := range trees {
		p := resolved(w.Path)
		if p == root || len(p) <= len(best) {
			continue
		}
		if dir == p || strings.HasPrefix(dir, p+string(filepath.Separator)) {
			best = p
		}
	}
	return best
}

func resolved(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Clean(p)
}

// bashCandidates are where a bash 4 or newer usually is: PATH first, then
// Homebrew (Apple silicon, Intel) and MacPorts, which a stock macOS PATH in an
// agent's shell may miss.
var bashCandidates = []string{"/opt/homebrew/bin/bash", "/usr/local/bin/bash", "/opt/local/bin/bash", "/bin/bash", "/usr/bin/bash"}

// FindBash is a bash 4 or newer to run the scripts with (lib.sh uses
// associative arrays and mapfile): bash on PATH, then the usual install
// folders. The error says which bash it found and how to get a newer one.
func FindBash() (string, error) {
	var candidates []string
	if p, err := exec.LookPath("bash"); err == nil {
		candidates = append(candidates, p)
	}
	return findBash(append(candidates, bashCandidates...))
}

func findBash(candidates []string) (string, error) {
	seen := map[string]bool{}
	var old []string
	for _, p := range candidates {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := os.Stat(p); err != nil {
			continue
		}
		out, err := boundedOutput(p, "-c", `echo "${BASH_VERSINFO[0]}"`)
		if err != nil {
			continue
		}
		major := strings.TrimSpace(string(out))
		if n, err := strconv.Atoi(major); err == nil && n >= 4 {
			return p, nil
		}
		old = append(old, fmt.Sprintf("%s is bash %s", p, major))
	}
	found := "no bash found"
	if len(old) > 0 {
		found = strings.Join(old, ", ")
	}
	return "", fmt.Errorf("guided checks need bash 4 or newer (%s; tried PATH and %s).\nInstall one: brew install bash (macOS ships bash 3.2); issue-cli finds it in /opt/homebrew/bin or /usr/local/bin without a PATH change", found, strings.Join(bashCandidates[:3], ", "))
}

// MachineRunPassed reads the newest machine run record of the script name
// under root: ran is false when there is none, ok when it has at least one
// step, no step failed in it (steps needing the owner's eyes, or skipped,
// are not failures) and its result: line, when it has one, says pass. A
// record with no step lines checked nothing; one whose result is fail ended
// before summary or ran no steps (lib 7 on).
func MachineRunPassed(root, name string) (ok, ran bool) {
	rec, ran := newestMachineRun(root, name)
	if !ran {
		return false, false
	}
	return recordPassed(rec), true
}

// recordPassed says whether a run record passed, as MachineRunPassed reads it.
func recordPassed(rec string) bool {
	steps := recordSteps(rec)
	if len(steps) == 0 {
		return false
	}
	for _, st := range steps {
		if st.Verdict == "fail" {
			return false
		}
	}
	for _, line := range strings.Split(rec, "\n") {
		if v, found := strings.CutPrefix(line, "result:"); found && strings.TrimSpace(v) != "pass" {
			return false
		}
	}
	return true
}

// MachineRuns is the machine run records of the script name under root, by
// path, with their text and modification time: what a repro run compares
// against (MarkRepro) to find the records it wrote, and to put back one it
// wrote over.
func MachineRuns(root, name string) map[string]Record {
	runs, _ := filepath.Glob(filepath.Join(root, RecordDir, name, "*-machine.txt"))
	out := make(map[string]Record, len(runs))
	for _, r := range runs {
		fi, err := os.Stat(r)
		if err != nil {
			continue
		}
		if data, err := os.ReadFile(r); err == nil {
			out[r] = Record{Text: string(data), Mod: fi.ModTime()}
		}
	}
	return out
}

// Record is one run record as MachineRuns read it.
type Record struct {
	Text string
	Mod  time.Time
}

// MarkRepro renames the machine run records of the script name under root
// that a repro run wrote (new since before, or rewritten) to *-repro.txt,
// which nothing that gates reads: MachineRunPassed and the owner-left
// readers keep reading the newest real machine run. A record the repro
// wrote over (a run in the same second has the same name) gets its old text
// back. It returns the newest repro record's path and whether it passed;
// path is "" when the run wrote none.
func MarkRepro(root, name string, before map[string]Record) (path string, passed bool) {
	now := MachineRuns(root, name)
	var wrote []string
	for p, rec := range now {
		if was, ok := before[p]; !ok || was.Text != rec.Text || !was.Mod.Equal(rec.Mod) {
			wrote = append(wrote, p)
		}
	}
	sort.Strings(wrote)
	for _, p := range wrote {
		repro := strings.TrimSuffix(p, "-machine.txt") + "-repro.txt"
		if err := os.WriteFile(repro, []byte(now[p].Text), 0o644); err != nil {
			continue
		}
		if was, ok := before[p]; ok {
			_ = os.WriteFile(p, []byte(was.Text), 0o644)
			_ = os.Chtimes(p, was.Mod, was.Mod)
		} else {
			_ = os.Remove(p)
		}
		path, passed = repro, recordPassed(now[p].Text)
	}
	return path, passed
}

// RunStep is one step line of a run record.
type RunStep struct {
	ID, Verdict string
	Boxes       []string
}

// OwnerLeft reports whether a machine run left the step to the owner: it
// needs their eyes, or it was skipped.
func (s RunStep) OwnerLeft() bool { return s.Verdict == "eyes" || s.Verdict == "skip" }

// MachineRunOwnerSteps is the steps the newest machine run of the script
// name under root left to the owner, with the boxes each names.
func MachineRunOwnerSteps(root, name string) []RunStep {
	steps, _ := machineRunSteps(root, name)
	var out []RunStep
	for _, st := range steps {
		if st.OwnerLeft() {
			out = append(out, st)
		}
	}
	return out
}

// machineRunSteps reads the step lines of the newest machine run record
// ("step <id> <verdict> boxes=<a,b> note=…"); ran is false when there is none.
func machineRunSteps(root, name string) (steps []RunStep, ran bool) {
	rec, ran := newestMachineRun(root, name)
	if !ran {
		return nil, false
	}
	return recordSteps(rec), true
}

// newestMachineRun is the text of the newest machine run record of the
// script name under root; ran is false when there is none. An unreadable
// record reads as one failing step.
func newestMachineRun(root, name string) (rec string, ran bool) {
	runs, _ := filepath.Glob(filepath.Join(root, RecordDir, name, "*-machine.txt"))
	if len(runs) == 0 {
		return "", false
	}
	sort.Strings(runs)
	data, err := os.ReadFile(runs[len(runs)-1])
	if err != nil {
		return "step ? fail note=unreadable record\n", true
	}
	return string(data), true
}

// recordSteps reads a record's step lines.
func recordSteps(rec string) (steps []RunStep) {
	for _, line := range strings.Split(rec, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "step" {
			continue
		}
		st := RunStep{ID: f[1], Verdict: f[2]}
		if len(f) > 3 {
			if boxes, ok := strings.CutPrefix(f[3], "boxes="); ok {
				for _, b := range strings.Split(boxes, ",") {
					if b != "" {
						st.Boxes = append(st.Boxes, b)
					}
				}
			}
		}
		if len(st.Boxes) == 0 {
			st.Boxes = []string{st.ID}
		}
		steps = append(steps, st)
	}
	return steps
}

// SettleMachineRun makes the newest machine run record of the script name
// under root say how the run that started at start and exited with code
// went, so the human-testing gate (MachineRunPassed) can't read an older
// record as this run's: when the script wrote no machine record after it
// started, or exited non-zero over a passing one, it writes a failing record
// itself and returns why. A stop (exit 130) is no verdict: nothing is written.
func SettleMachineRun(root, name string, start time.Time, code int) (why string) {
	if code == 130 {
		return ""
	}
	dir := filepath.Join(root, RecordDir, name)
	runs, _ := filepath.Glob(filepath.Join(dir, "*-machine.txt"))
	sort.Strings(runs)
	fresh := false
	if len(runs) > 0 {
		if fi, err := os.Stat(runs[len(runs)-1]); err == nil && !fi.ModTime().Before(start.Truncate(time.Second)) {
			fresh = true
		}
	}
	switch ok, _ := MachineRunPassed(root, name); {
	case !fresh:
		why = fmt.Sprintf("the script wrote no run record (exit %d): it never reached summary", code)
	case code != 0 && ok:
		why = fmt.Sprintf("the script exited %d after a passing summary", code)
	default:
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return why
	}
	rec := fmt.Sprintf("script: %s\nmode: machine\nwritten by: issue-cli check-script\nresult: fail\nnote: %s\n", name, why)
	_ = os.WriteFile(filepath.Join(dir, freeStamp(dir, time.Now())+"-machine.txt"), []byte(rec), 0o644)
	return why
}

// freeStamp is the name stamp of a run record written into dir at at: the
// UTC second, and when dir already holds a file of that second, the second
// with .01, .02 … after it, as the lib's _ck_free_stamp names them. A run in
// the same second so never writes over another's record, and the later one
// sorts last ('.' sorts after '-'), where MachineRunPassed reads the newest.
func freeStamp(dir string, at time.Time) string {
	stamp := at.UTC().Format("20060102T150405Z")
	s := stamp
	for n := 1; ; n++ {
		if taken, _ := filepath.Glob(filepath.Join(dir, s+"-*")); len(taken) == 0 {
			return s
		}
		s = fmt.Sprintf("%s.%02d", stamp, n)
	}
}

// execLimit bounds one git or bash call: the viewer's checks page reads
// a check's history on a request, as issue-cli checks does in a command.
const execLimit = 30 * time.Second

// boundedOutput is name args' stdout, killed after execLimit.
func boundedOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), execLimit)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// boundedRun runs name args, killed after execLimit.
func boundedRun(name string, args ...string) error {
	_, err := boundedOutput(name, args...)
	return err
}
