package tracker

import (
	"fmt"
	"strings"
	"time"
)

// ShipRun is one issue-cli ship run past its preflight: where its seconds
// went. internal/ship fills it, the ship command records it in the stats
// sidecar (RecordShip) and the trace puts it on the span it ran in.
type ShipRun struct {
	At     time.Time `json:"at"`
	Landed bool      `json:"landed"`
	// LockWaitSec is the time the fast-forward spent trying again while
	// another git held the main checkout's index.lock, over every round.
	LockWaitSec float64 `json:"lock_wait_sec"`
	// MergeSec is the time spent merging main into the branch, over every
	// round.
	MergeSec float64 `json:"merge_sec"`
	// Rounds is one entry per round's check, in order.
	Rounds []ShipRound `json:"rounds,omitempty"`
	// LandedCheckSec is the full check on the landed tree; nil when it
	// did not run.
	LandedCheckSec *float64 `json:"landed_check_sec,omitempty"`
	TotalSec       float64  `json:"total_sec"`
}

// ShipRound is one round's check: ShipCheck, ShipRecheck or ShipSkipped
// (a remembered PASS or make validate's own record: no check ran).
type ShipRound struct {
	Check string  `json:"check"`
	Sec   float64 `json:"sec"`
}

// The checks a ShipRound names.
const (
	ShipCheck   = "check"
	ShipRecheck = "re-check"
	ShipSkipped = "skipped"
)

// Line is the run's seconds as ship's verdict ends with them:
// "[lock wait 0s, merge 2s, round 1 check 412s, landed check 398s, total 860s]".
func (r ShipRun) Line() string {
	parts := []string{"lock wait " + secs(r.LockWaitSec), "merge " + secs(r.MergeSec)}
	for i, rd := range r.Rounds {
		parts = append(parts, fmt.Sprintf("round %d %s %s", i+1, rd.Check, secs(rd.Sec)))
	}
	if r.LandedCheckSec != nil {
		parts = append(parts, "landed check "+secs(*r.LandedCheckSec))
	}
	parts = append(parts, "total "+secs(r.TotalSec))
	return "[" + strings.Join(parts, ", ") + "]"
}

func secs(s float64) string { return fmt.Sprintf("%.0fs", s) }

// RecordShip appends one ship run to the issue's stats sidecar.
func RecordShip(issuePath string, r ShipRun) error {
	return withIssueLock(issuePath, func() error {
		store, err := LoadStats(issuePath)
		if err != nil {
			return err
		}
		r.At = r.At.UTC()
		store.Ships = append(store.Ships, r)
		return SaveStats(issuePath, store)
	})
}
