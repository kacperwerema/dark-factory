package tracker

import (
	"strings"
	"time"
)

// StageSpan is one stretch of an issue's worker under routing: stages:: the
// model and stage of a launch, from its start until the next launch.
type StageSpan struct {
	Model, Stage string
	From         time.Time
}

// StagePart is an issue's work on one model in one stage: the red rounds
// that ran while it did, and its spans (one per stretch: plan, build, back
// to plan after a question, build again).
type StagePart struct {
	Model, Stage string
	RedRounds    int
	Spans        []TimeSpan
}

// TokenPoint is tokens spent at one time (one transcript record), for
// splitting an issue's tokens by the stage model that ran then.
type TokenPoint struct {
	At     time.Time
	Tokens int64
}

// TimeSpan is [From, To); a zero To runs on.
type TimeSpan struct {
	From, To time.Time
}

// Contains reports whether t falls in the span.
func (s TimeSpan) Contains(t time.Time) bool {
	return !t.Before(s.From) && (s.To.IsZero() || t.Before(s.To))
}

// StageParts splits issue slug's worker by stage model: one part per model
// and stage its launches ran on, each with the red rounds recorded while it
// ran (a round before the first launch counts for the first). Nil when no
// launch ran under the stages (no dispatch has a Stage): such an issue keeps
// its one WorkerModel.
func StageParts(store StatsStore, slug string) []StagePart {
	session := AgentSessionName(slug)
	var spans []StageSpan
	staged := false
	for _, d := range store.Dispatches {
		if d.Session != session {
			continue
		}
		m := strings.TrimSpace(d.Model)
		if m == "" {
			m = ModelUnnamed
		}
		if d.Stage != "" {
			staged = true
		}
		if n := len(spans); n > 0 && spans[n-1].Model == m && spans[n-1].Stage == d.Stage {
			continue
		}
		spans = append(spans, StageSpan{Model: m, Stage: d.Stage, From: d.At})
	}
	if !staged {
		return nil
	}
	var parts []StagePart
	index := map[[2]string]int{}
	partOf := make([]int, len(spans))
	for i, s := range spans {
		k := [2]string{s.Model, s.Stage}
		j, ok := index[k]
		if !ok {
			j = len(parts)
			index[k] = j
			parts = append(parts, StagePart{Model: s.Model, Stage: s.Stage})
		}
		partOf[i] = j
		ts := TimeSpan{From: s.From}
		if i+1 < len(spans) {
			ts.To = spans[i+1].From
		}
		if i == 0 {
			ts.From = time.Time{}
		}
		parts[j].Spans = append(parts[j].Spans, ts)
	}
	seen := map[string]bool{}
	for _, r := range store.Rounds {
		if !r.Red {
			continue
		}
		if r.Head != "" {
			k := r.Check + "\x00" + r.Head
			if seen[k] {
				continue
			}
			seen[k] = true
		}
		i := 0
		for i+1 < len(spans) && !r.At.Before(spans[i+1].From) {
			i++
		}
		parts[partOf[i]].RedRounds++
	}
	return parts
}

// StageLabel is a part's model as the by-model table shows it:
// "claude-sonnet-5-5 (build)", or the model alone without a stage.
func StageLabel(model, stage string) string {
	if stage == "" {
		return model
	}
	return model + " (" + stage + ")"
}
