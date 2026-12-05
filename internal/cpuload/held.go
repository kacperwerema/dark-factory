package cpuload

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/jsonfile"
	"github.com/kacperwerema/dark-factory/internal/viewerstate"
)

// The held-minutes ledger: each lead tick whose start was held and that
// started nothing credits the time since its previous tick, at most
// CreditCap, to the hold's kind on that day. One file per project
// (machine/held/<project>.json), so each project's tick is its one writer.

// CreditCap is the most one held tick counts: ticks run every few minutes,
// and a tick after a night asleep must not write the night
// (factory/the-tick-records-cpu-per-project-…#D-4).
const CreditCap = 10 * time.Minute

// HeldKeep is how many days the ledger keeps.
const HeldKeep = 60

// Kinds are the hold kinds the ledger prints as columns, in order; the
// rest add up under "other". "memory" counts mem-guard's refusals too.
var Kinds = []string{"load", "memory", "gap", "turn", "workers"}

// Ledger is one project's held minutes per day ("2006-01-02", local) and
// kind.
type Ledger struct {
	Days map[string]map[string]float64 `json:"days"`
}

// HeldDir is the ledger folder in the state dir, "" without one.
func HeldDir() string {
	d := viewerstate.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "machine", "held")
}

// HeldPath is project's ledger file in dir.
func HeldPath(dir, project string) string {
	if dir == "" || project == "" {
		return ""
	}
	return filepath.Join(dir, project+".json")
}

// LoadLedger reads a ledger; a missing or broken file is an empty one.
func LoadLedger(path string) Ledger {
	l := Ledger{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &l)
	}
	if l.Days == nil {
		l.Days = map[string]map[string]float64{}
	}
	return l
}

// Credit is how long a held tick at now counts after its previous tick at
// prev: the time between, at most CreditCap; nothing on a first tick or a
// clock that went back.
func Credit(prev, now time.Time) time.Duration {
	if prev.IsZero() || !now.After(prev) {
		return 0
	}
	d := now.Sub(prev)
	if d > CreditCap {
		d = CreditCap
	}
	return d
}

// LedgerKind is the column a hold kind counts under: mem-guard's refusals
// and a missing mem-guard are memory.
func LedgerKind(kind string) string {
	switch kind {
	case "mem-guard", "mem-guard-missing":
		return "memory"
	}
	return kind
}

// Add credits d to kind on now's local day and drops days older than
// HeldKeep.
func (l *Ledger) Add(kind string, d time.Duration, now time.Time) {
	if kind == "" || d <= 0 {
		return
	}
	if l.Days == nil {
		l.Days = map[string]map[string]float64{}
	}
	day := now.Local().Format("2006-01-02")
	if l.Days[day] == nil {
		l.Days[day] = map[string]float64{}
	}
	l.Days[day][LedgerKind(kind)] += d.Minutes()
	cut := now.Local().AddDate(0, 0, -HeldKeep).Format("2006-01-02")
	for k := range l.Days {
		if k < cut {
			delete(l.Days, k)
		}
	}
}

// AddHeld credits a held tick to project's ledger in dir: kind held it at
// now, its previous tick was at prev.
func AddHeld(dir, project, kind string, prev, now time.Time) error {
	path := HeldPath(dir, project)
	d := Credit(prev, now)
	if path == "" || kind == "" || d <= 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	l := LoadLedger(path)
	l.Add(kind, d, now)
	return jsonfile.Write(path, l, 0o600)
}

// Minutes is the ledger's minutes per kind over the days from since to
// until, both local dates ("2006-01-02") and inclusive.
func (l Ledger) Minutes(since, until string) map[string]float64 {
	out := map[string]float64{}
	for day, kinds := range l.Days {
		if day < since || day > until {
			continue
		}
		for k, m := range kinds {
			out[k] += m
		}
	}
	return out
}

// Ledgers reads every project's ledger in dir, by project.
func Ledgers(dir string) map[string]Ledger {
	out := map[string]Ledger{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		out[strings.TrimSuffix(name, ".json")] = LoadLedger(filepath.Join(dir, name))
	}
	return out
}

// SortedProjects is ls's keys in order.
func SortedProjects(ls map[string]Ledger) []string {
	var out []string
	for p := range ls {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
