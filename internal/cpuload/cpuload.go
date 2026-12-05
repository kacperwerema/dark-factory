// Package cpuload reads whose processes make the machine's CPU load: one
// ps sample summed per project with each project's top sources, kept in
// the state dir's machine/cpu.jsonl, and the held-minutes ledger the lead
// tick writes per project and hold kind (held.go).
//
// Auto-start's load hold is machine-wide (internal/autostart): on
// 2026-11-23 DF was held on load for about three hours and nothing could
// say whose processes made it (factory/the-tick-records-cpu-per-project-…).
// This package records; it decides nothing.
package cpuload

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/gitfile"
	"github.com/kacperwerema/dark-factory/internal/viewerstate"
)

// Other is the name of the CPU no project owns: the system, the owner's
// apps, other users' processes.
const Other = "other"

// TopN is how many sources each project keeps, and how many projects the
// hold line names.
const TopN = 3

// Proc is one process as the sampler reads it: CPU is ps's %cpu (percent
// of one core, so it can pass 100), CPUTime its time on the CPU so far.
type Proc struct {
	PID, PPID int
	CPU       float64
	CPUTime   time.Duration
	Command   string
}

// psLimit bounds the ps and lsof calls the lead tick makes for a sample.
const psLimit = 10 * time.Second

// ps lists every process with its CPU; a var for tests.
var ps = func() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), psLimit)
	defer cancel()
	return exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=", "-o", "ppid=", "-o", "%cpu=", "-o", "time=", "-o", "command=").Output()
}

// ParsePS reads `ps -o pid= -o ppid= -o %cpu= -o time= -o command=`
// (the time column may be left out); lines that don't parse are skipped.
func ParsePS(out string) []Proc {
	var procs []Proc
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		cpu, err3 := strconv.ParseFloat(strings.Replace(f[2], ",", ".", 1), 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		p := Proc{PID: pid, PPID: ppid, CPU: cpu}
		rest := f[3:]
		if d, ok := ParseCPUTime(rest[0]); ok && len(rest) > 1 {
			p.CPUTime, rest = d, rest[1:]
		}
		p.Command = strings.Join(rest, " ")
		procs = append(procs, p)
	}
	return procs
}

// Owner is a project and what marks its processes: the folders its work
// runs in (its root, so its worktrees too) and, for a project whose agents
// are windows of one shared tmux session, that session's name.
type Owner struct {
	Project string
	Roots   []string
	Session string
}

// Pane is one tmux pane: its process, its session and the folder the
// session started in.
type Pane struct {
	PID     int
	Session string
	Path    string
}

// Source is one kind of process in a project: the command's base name,
// how many ran and their CPU.
type Source struct {
	Name string  `json:"name"`
	N    int     `json:"n"`
	CPU  float64 `json:"cpu"`
}

// ProjectCPU is one project's CPU in a sample and its top sources.
type ProjectCPU struct {
	Project string   `json:"project"`
	CPU     float64  `json:"cpu"`
	Top     []Source `json:"top,omitempty"`
}

// Sample is one reading: the load, the machine's summed %cpu and the
// projects by CPU, highest first (Other among them); Orphans are the
// orphaned test processes it found (orphans.go).
type Sample struct {
	At       time.Time    `json:"at"`
	Load1    float64      `json:"load1,omitempty"`
	Load5    float64      `json:"load5,omitempty"`
	Cores    int          `json:"cores,omitempty"`
	Total    float64      `json:"total"`
	Projects []ProjectCPU `json:"projects,omitempty"`
	Orphans  []Orphan     `json:"orphans,omitempty"`
}

// maxDepth is how far up the process tree a process looks for its project.
const maxDepth = 32

// Attribute is each process's project: its own or its nearest ancestor's
// command naming an owner's root (the longest root wins), or the ancestor
// being a pane of an owner's session; else Other.
func Attribute(procs []Proc, owners []Owner, panes []Pane) map[int]string {
	return attribute(procs, owners, panes, nil)
}

// attribute is Attribute with fixed: processes whose project is known
// already (an orphaned test is OrphanProject's), and so their children's.
func attribute(procs []Proc, owners []Owner, panes []Pane, fixed map[int]string) map[int]string {
	parent := map[int]int{}
	byPID := map[int]Proc{}
	for _, p := range procs {
		parent[p.PID] = p.PPID
		byPID[p.PID] = p
	}
	paneOf := map[int]string{}
	for _, pn := range panes {
		if proj := paneProject(pn, owners); proj != "" {
			paneOf[pn.PID] = proj
		}
	}
	own := map[int]string{}
	for _, p := range procs {
		proj := Other
		pid := p.PID
		var chain []int
		for depth := 0; depth < maxDepth && pid > 1; depth++ {
			if got, ok := own[pid]; ok {
				proj = got
				break
			}
			chain = append(chain, pid)
			if got := fixed[pid]; got != "" {
				proj = got
				break
			}
			if got := paneOf[pid]; got != "" {
				proj = got
				break
			}
			if got := rootIn(byPID[pid].Command, owners); got != "" {
				proj = got
				break
			}
			pid = parent[pid]
		}
		// A process that found nothing of its own takes its ancestor's
		// answer; so does every process on the way up.
		for _, c := range chain {
			own[c] = proj
		}
		own[p.PID] = proj
	}
	return own
}

// paneProject is the project of a pane: the owner whose shared session it
// is in, else the one whose root holds its session's folder.
func paneProject(pn Pane, owners []Owner) string {
	for _, o := range owners {
		if o.Session != "" && o.Session == pn.Session {
			return o.Project
		}
	}
	return longestRoot(pn.Path, owners, func(s, root string) bool {
		return s == root || strings.HasPrefix(s, root+"/")
	})
}

// rootIn is the owner whose root the command names, the longest root
// first (a project inside another's folder is its own).
func rootIn(cmd string, owners []Owner) string {
	if cmd == "" {
		return ""
	}
	return longestRoot(cmd, owners, func(s, root string) bool {
		i := strings.Index(s, root)
		for i >= 0 {
			end := i + len(root)
			if end == len(s) || s[end] == '/' || s[end] == ' ' {
				return true
			}
			next := strings.Index(s[i+1:], root)
			if next < 0 {
				return false
			}
			i += 1 + next
		}
		return false
	})
}

func longestRoot(s string, owners []Owner, match func(s, root string) bool) string {
	best, bestLen := "", 0
	for _, o := range owners {
		for _, r := range o.Roots {
			r = strings.TrimRight(filepath.Clean(r), "/")
			if r == "" || r == "." || r == "/" || len(r) <= bestLen {
				continue
			}
			if match(s, r) {
				best, bestLen = o.Project, len(r)
			}
		}
	}
	return best
}

// Name is a process's source name: its command's base name ("go",
// "solver"), with an interpreter's script for node and python
// ("node vitest").
func Name(cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return "?"
	}
	base := filepath.Base(f[0])
	if base == "node" || strings.HasPrefix(base, "python") {
		for _, a := range f[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			s := filepath.Base(a)
			if s == "." || s == "/" {
				break
			}
			if strings.HasSuffix(s, ".js") || strings.HasSuffix(s, ".mjs") || strings.HasSuffix(s, ".cjs") {
				// node_modules/vitest/vitest.mjs: the package says more.
				if d := filepath.Base(filepath.Dir(a)); d != "." && d != "bin" && d != "dist" {
					s = d
				} else {
					s = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s, ".js"), ".mjs"), ".cjs")
				}
			}
			return base + " " + s
		}
	}
	return base
}

// Sum is the sample of procs: each project's CPU and its top TopN
// sources, an orphaned test process (and its children) OrphanProject's,
// its source OrphanSource.
func Sum(procs []Proc, owners []Owner, panes []Pane, at time.Time) Sample {
	orphans := Orphans(procs)
	fixed := map[int]string{}
	for _, o := range orphans {
		fixed[o.PID] = OrphanProject
	}
	own := attribute(procs, owners, panes, fixed)
	type acc struct {
		cpu     float64
		sources map[string]*Source
	}
	per := map[string]*acc{}
	s := Sample{At: at, Orphans: orphans}
	for _, p := range procs {
		if p.CPU <= 0 {
			continue
		}
		s.Total += p.CPU
		proj := own[p.PID]
		a := per[proj]
		if a == nil {
			a = &acc{sources: map[string]*Source{}}
			per[proj] = a
		}
		a.cpu += p.CPU
		name := Name(p.Command)
		if _, ok := fixed[p.PID]; ok {
			name = OrphanSource
		}
		src := a.sources[name]
		if src == nil {
			src = &Source{Name: name}
			a.sources[name] = src
		}
		src.N++
		src.CPU += p.CPU
	}
	for proj, a := range per {
		pc := ProjectCPU{Project: proj, CPU: round1(a.cpu)}
		for _, src := range a.sources {
			pc.Top = append(pc.Top, Source{Name: src.Name, N: src.N, CPU: round1(src.CPU)})
		}
		sort.Slice(pc.Top, func(i, j int) bool {
			if pc.Top[i].CPU != pc.Top[j].CPU {
				return pc.Top[i].CPU > pc.Top[j].CPU
			}
			return pc.Top[i].Name < pc.Top[j].Name
		})
		if len(pc.Top) > TopN {
			pc.Top = pc.Top[:TopN]
		}
		s.Projects = append(s.Projects, pc)
	}
	sortProjects(s.Projects)
	s.Total = round1(s.Total)
	return s
}

func sortProjects(ps []ProjectCPU) {
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].CPU != ps[j].CPU {
			return ps[i].CPU > ps[j].CPU
		}
		return ps[i].Project < ps[j].Project
	})
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// Share is project's part of the sample's CPU, in percent.
func (s Sample) Share(pc ProjectCPU) float64 {
	if s.Total <= 0 {
		return 0
	}
	return 100 * pc.CPU / s.Total
}

// Split is the sample as the hold line's tail: the top TopN projects with
// their share and top sources, then Other's share, "orchard 61% (solver
// x6, node vitest), dark-factory 24% (go x4), other 9%". A project under
// 1% is left out; an empty sample is "".
func Split(s Sample) string {
	var parts []string
	var other *ProjectCPU
	n := 0
	for i := range s.Projects {
		pc := s.Projects[i]
		if pc.Project == Other {
			other = &s.Projects[i]
			continue
		}
		share := s.Share(pc)
		if n >= TopN || share < 1 {
			continue
		}
		n++
		parts = append(parts, fmt.Sprintf("%s %.0f%%%s", pc.Project, share, sources(pc.Top)))
	}
	if other != nil && s.Share(*other) >= 1 {
		parts = append(parts, fmt.Sprintf("%s %.0f%%%s", Other, s.Share(*other), sources(other.Top[:min(1, len(other.Top))])))
	}
	return strings.Join(parts, ", ")
}

// sources is " (solver x6, go)", "" without any.
func sources(top []Source) string {
	if len(top) == 0 {
		return ""
	}
	var names []string
	for _, src := range top {
		if src.N > 1 {
			names = append(names, fmt.Sprintf("%s x%d", src.Name, src.N))
		} else {
			names = append(names, src.Name)
		}
	}
	return " (" + strings.Join(names, ", ") + ")"
}

// Read takes a sample now: ps, then Sum. A ps that fails is an error and
// no sample.
func Read(owners []Owner, panes []Pane, at time.Time) (Sample, error) {
	out, err := ps()
	if err != nil {
		return Sample{}, err
	}
	return Sum(ParsePS(string(out)), owners, panes, at), nil
}

// Every is how often cpu.jsonl gets a line, whichever lead ticks; Keep is
// how far back it goes.
const (
	Every = 5 * time.Minute
	Keep  = 14 * 24 * time.Hour
)

// Path is cpu.jsonl in the state dir, "" without one.
func Path() string {
	d := viewerstate.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "machine", "cpu.jsonl")
}

// tailSize is how much of the file's end Record reads for its newest line.
const tailSize = 16 << 10

// Record appends s to the file at path when its newest line is Every old
// or more, and reports whether it wrote. When the first line is older than
// Keep the file is written again with the last Keep only (once a day at
// most: a line a day past Keep starts it). Two leads pruning at once may
// lose a line; nothing reads the file for a decision.
func Record(path string, s Sample) (bool, error) {
	if path == "" {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if last, ok := newest(path); ok && s.At.Sub(last) < Every && !s.At.Before(last) {
		return false, nil
	}
	line, err := json.Marshal(s)
	if err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	_, werr := f.Write(append(line, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return false, werr
	}
	if first, ok := oldest(path); ok && s.At.Sub(first) > Keep+24*time.Hour {
		if err := prune(path, s.At.Add(-Keep)); err != nil {
			return true, err
		}
	}
	return true, nil
}

// newest is the time of the file's last line.
func newest(path string) (time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return time.Time{}, false
	}
	off := st.Size() - tailSize
	if off < 0 {
		off = 0
	}
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return time.Time{}, false
	}
	lines := bytes.Split(bytes.TrimRight(buf, "\n"), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		var s struct {
			At time.Time `json:"at"`
		}
		if json.Unmarshal(lines[i], &s) == nil && !s.At.IsZero() {
			return s.At, true
		}
	}
	return time.Time{}, false
}

// oldest is the time of the file's first line.
func oldest(path string) (time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var s struct {
			At time.Time `json:"at"`
		}
		if json.Unmarshal(sc.Bytes(), &s) == nil && !s.At.IsZero() {
			return s.At, true
		}
	}
	return time.Time{}, false
}

// prune writes the file again with the lines from since on.
func prune(path string, since time.Time) error {
	all := Load(path, time.Time{}, time.Time{})
	var buf bytes.Buffer
	for _, s := range all {
		if s.At.Before(since) {
			continue
		}
		line, err := json.Marshal(s)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return gitfile.WriteAtomic(path, buf.Bytes(), 0o600)
}

// Load reads the file's samples from since up to until (zero: no bound);
// a broken line is skipped.
func Load(path string, since, until time.Time) []Sample {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Sample
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var s Sample
		if json.Unmarshal(sc.Bytes(), &s) != nil || s.At.IsZero() {
			continue
		}
		if (!since.IsZero() && s.At.Before(since)) || (!until.IsZero() && s.At.After(until)) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// Over is whether the sample's load held: both averages at or over limit
// (the core count unless the owner set max_load).
func (s Sample) Over(limit float64) bool {
	if limit <= 0 {
		limit = float64(s.Cores)
	}
	return limit > 0 && s.Load1 >= limit && s.Load5 >= limit
}

// Mean is the samples' average share per project, highest first, each with
// the sources that used the most CPU over them.
func Mean(samples []Sample) Sample {
	out := Sample{}
	if len(samples) == 0 {
		return out
	}
	type acc struct {
		cpu     float64
		sources map[string]*Source
	}
	per := map[string]*acc{}
	for _, s := range samples {
		if s.Total <= 0 {
			continue
		}
		out.Total += s.Total
		for _, pc := range s.Projects {
			a := per[pc.Project]
			if a == nil {
				a = &acc{sources: map[string]*Source{}}
				per[pc.Project] = a
			}
			a.cpu += pc.CPU
			for _, src := range pc.Top {
				t := a.sources[src.Name]
				if t == nil {
					t = &Source{Name: src.Name}
					a.sources[src.Name] = t
				}
				t.CPU += src.CPU
				if src.N > t.N {
					t.N = src.N
				}
			}
		}
	}
	for proj, a := range per {
		pc := ProjectCPU{Project: proj, CPU: round1(a.cpu)}
		for _, src := range a.sources {
			pc.Top = append(pc.Top, Source{Name: src.Name, N: src.N, CPU: round1(src.CPU)})
		}
		sort.Slice(pc.Top, func(i, j int) bool {
			if pc.Top[i].CPU != pc.Top[j].CPU {
				return pc.Top[i].CPU > pc.Top[j].CPU
			}
			return pc.Top[i].Name < pc.Top[j].Name
		})
		if len(pc.Top) > TopN {
			pc.Top = pc.Top[:TopN]
		}
		out.Projects = append(out.Projects, pc)
	}
	sortProjects(out.Projects)
	out.Total = round1(out.Total)
	return out
}
