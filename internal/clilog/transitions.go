package clilog

import (
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/telemetry"
)

// TransitionsByStatus splits the transition calls in the clilog at path (and
// its rotated .1) since since by destination status (--to, lowercased): calls,
// refused (a non-zero exit) and the p50 and max duration, most calls first,
// ties by status. A record naming another --project than project is skipped,
// and so is one without a duration (written before v0.54) or a --to.
// telemetry report's Commands line has one p50 for every transition: a move
// into shipping runs other gates than a move into testing.
func TransitionsByStatus(path, project string, since time.Time) []telemetry.TransitionStat {
	type acc struct {
		refused int
		durs    []int64
	}
	by := map[string]*acc{}
	Read(path, func(r Record) {
		if r.DurMS == nil || r.Exit == nil {
			return
		}
		if p := projectFlag(r.Args); p != "" && project != "" && p != project {
			return
		}
		if t := r.Start(); t.IsZero() || t.Before(since) {
			return
		}
		args := StripGlobal(r.Args)
		if len(args) == 0 || args[0] != "transition" {
			return
		}
		to := strings.ToLower(strings.TrimSpace(FlagValue(args, "--to")))
		if to == "" {
			return
		}
		a := by[to]
		if a == nil {
			a = &acc{}
			by[to] = a
		}
		if *r.Exit != 0 {
			a.refused++
		}
		a.durs = append(a.durs, *r.DurMS)
	})
	out := make([]telemetry.TransitionStat, 0, len(by)) // never nil: a JSON list, not null
	for to, a := range by {
		sort.Slice(a.durs, func(i, j int) bool { return a.durs[i] < a.durs[j] })
		out = append(out, telemetry.TransitionStat{To: to, Calls: len(a.durs), Refused: a.refused,
			P50MS: a.durs[len(a.durs)/2], MaxMS: a.durs[len(a.durs)-1]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Calls != out[j].Calls {
			return out[i].Calls > out[j].Calls
		}
		return out[i].To < out[j].To
	})
	return out
}
