package clilog

import (
	"sort"
	"time"

	"github.com/kacperwerema/dark-factory/internal/telemetry"
)

// TopRules counts the refused calls in the clilog at path (and its rotated
// .1) by the rule that refused them (Record.Rule), since since: the n
// rules with the most refusals, most first, ties by name; n <= 0 keeps
// all. A record naming another --project than project is skipped (a test
// run in an agent's shell logs its fixture projects), and so is a call that
// exited 0 or names no rule.
func TopRules(path, project string, since time.Time, n int) []telemetry.RuleCount {
	counts := map[string]int{}
	Read(path, func(r Record) {
		if r.Rule == "" || r.Exit == nil || *r.Exit == 0 {
			return
		}
		if p := projectFlag(r.Args); p != "" && project != "" && p != project {
			return
		}
		if t := r.Start(); t.IsZero() || t.Before(since) {
			return
		}
		counts[r.Rule]++
	})
	out := make([]telemetry.RuleCount, 0, len(counts)) // never nil: a JSON list, not null
	for rule, c := range counts {
		out = append(out, telemetry.RuleCount{Rule: rule, Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Rule < out[j].Rule
	})
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}
