package outputs

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/period"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Schedule is a department's parsed release: block: one or more budgets
// (how many outputs of their kinds go live a day, drawn per day, and a
// week), at what local time and on which weekdays. See
// docs/departments.md#publishing-queue.
type Schedule struct {
	// Budgets each pace their own kinds; one when the block is written in
	// the single form (per_day: on release: itself).
	Budgets []*Budget
	// Hour and Minute are the local release time.
	Hour, Minute int
	// Days are the weekdays that release; all seven when the block names none.
	Days map[time.Weekday]bool
	// Seed makes a day's draw the same on every call: the project and the
	// department.
	Seed string
	// split is a block written with budgets:.
	split bool
}

// Budget is one budget of a schedule: its kinds' day count (Min..Max,
// drawn per day) and week cap, counted apart from the other budgets.
type Budget struct {
	Min, Max int
	// Week caps an ISO week (Monday to Sunday, local); 0 no cap.
	Week int
	// Kinds are the output kinds it paces (lower case).
	Kinds []string
	// seed draws its days: the schedule's seed for the single form (so a
	// schedule written before budgets: draws the same days), the seed and
	// its first kind for each of budgets:.
	seed string
}

// DefaultReleaseKinds are the kinds a release: paces when it names none:
// new posts. A report or a refreshed page goes out at once.
var DefaultReleaseKinds = []string{"post"}

// Paces reports whether the schedule paces outputs of kind.
func (s *Schedule) Paces(kind string) bool {
	return s.Budget(kind) != nil
}

// Budget is the budget that paces kind; nil when none does.
func (s *Schedule) Budget(kind string) *Budget {
	kind = strings.ToLower(strings.TrimSpace(kind))
	for _, b := range s.Budgets {
		if slices.Contains(b.Kinds, kind) {
			return b
		}
	}
	return nil
}

// slotBudget is the budget an output of kind takes its slot from: its own;
// in the single form, the one budget even for a kind it doesn't pace (as
// before budgets:); else an error naming the paced kinds.
func (s *Schedule) slotBudget(kind string) (*Budget, error) {
	if b := s.Budget(kind); b != nil {
		return b, nil
	}
	if !s.split && len(s.Budgets) == 1 {
		return s.Budgets[0], nil
	}
	var kinds []string
	for _, b := range s.Budgets {
		kinds = append(kinds, b.Kinds...)
	}
	return nil, fmt.Errorf("release: paces %s, not %q: give the date with --at YYYY-MM-DD[THH:MM], or add the kind to a budget (docs/departments.md#publishing-queue)", strings.Join(kinds, ", "), kind)
}

// DefaultReleaseAt is the release time when release: names none.
const DefaultReleaseAt = "09:00"

// maxSlotDays is how far ahead NextSlot looks for a free day.
const maxSlotDays = 366

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// ParseSchedule reads a release: block; seed names the project and
// department (ScheduleFor sets it). An error names the field and the form
// it wants.
func ParseSchedule(r *tracker.ReleaseSchedule, seed string) (*Schedule, error) {
	if r == nil {
		return nil, nil
	}
	s := &Schedule{Seed: seed, Days: map[time.Weekday]bool{}}
	if len(r.Budgets) > 0 {
		if strings.TrimSpace(r.PerDay) != "" || r.PerWeek != 0 || len(r.Kinds) > 0 {
			return nil, fmt.Errorf("release: budgets: and per_day/per_week/kinds on release: itself: write one form, each budget with its own kinds, per_day and per_week")
		}
		s.split = true
		owner := map[string]int{}
		for i, rb := range r.Budgets {
			where := fmt.Sprintf("release: budgets[%d]: ", i+1)
			b, err := parseBudget(rb.PerDay, rb.PerWeek, where)
			if err != nil {
				return nil, err
			}
			b.Kinds = lowerKinds(rb.Kinds)
			if len(b.Kinds) == 0 {
				return nil, fmt.Errorf("%skinds is missing: the output kinds it paces ([post])", where)
			}
			for _, k := range b.Kinds {
				if j, ok := owner[k]; ok {
					return nil, fmt.Errorf("%skind %q is in budgets[%d] too: a kind takes its slots from one budget", where, k, j)
				}
				owner[k] = i + 1
			}
			b.seed = seed + "|" + b.Kinds[0]
			s.Budgets = append(s.Budgets, b)
		}
	} else {
		b, err := parseBudget(r.PerDay, r.PerWeek, "release: ")
		if err != nil {
			return nil, err
		}
		b.Kinds = lowerKinds(r.Kinds)
		if len(b.Kinds) == 0 {
			b.Kinds = slices.Clone(DefaultReleaseKinds)
		}
		b.seed = seed
		s.Budgets = []*Budget{b}
	}
	at := strings.TrimSpace(r.At)
	if at == "" {
		at = DefaultReleaseAt
	}
	t, err := time.Parse("15:04", at)
	if err != nil {
		return nil, fmt.Errorf("release: at %q: a local time HH:MM (09:00)", r.At)
	}
	s.Hour, s.Minute = t.Hour(), t.Minute()
	for _, d := range r.Days {
		wd, ok := weekdays[strings.ToLower(strings.TrimSpace(d))]
		if !ok {
			return nil, fmt.Errorf("release: days %q: mon, tue, wed, thu, fri, sat or sun", d)
		}
		s.Days[wd] = true
	}
	if len(s.Days) == 0 {
		for _, wd := range weekdays {
			s.Days[wd] = true
		}
	}
	return s, nil
}

// parseBudget reads a per_day and a per_week; where prefixes an error.
func parseBudget(perDay string, perWeek int, where string) (*Budget, error) {
	b := &Budget{Week: perWeek}
	per := strings.TrimSpace(perDay)
	if per == "" {
		return nil, fmt.Errorf("%sper_day is missing: a count (2) or a range (1-2)", where)
	}
	lo, hi, isRange := strings.Cut(per, "-")
	var err1, err2 error
	b.Min, err1 = strconv.Atoi(strings.TrimSpace(lo))
	b.Max = b.Min
	if isRange {
		b.Max, err2 = strconv.Atoi(strings.TrimSpace(hi))
	}
	if err1 != nil || err2 != nil || b.Min < 1 || b.Max < b.Min {
		return nil, fmt.Errorf("%sper_day %q: a count of 1 or more (2) or a range (1-2)", where, per)
	}
	if b.Week < 0 {
		return nil, fmt.Errorf("%sper_week %d: 0 (no cap) or more", where, b.Week)
	}
	return b, nil
}

// lowerKinds is kinds trimmed and lower case, blanks left out.
func lowerKinds(in []string) []string {
	var out []string
	for _, k := range in {
		if k = strings.ToLower(strings.TrimSpace(k)); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// ScheduleFor is department key's release schedule: nil when it has no
// release: block (outputs publish at once), an error when the block doesn't
// parse.
func ScheduleFor(p *tracker.Project, key string) (*Schedule, error) {
	if p == nil {
		return nil, nil
	}
	for _, d := range p.Departments {
		if DeptKey(d.Name) == key && d.Release != nil {
			return ParseSchedule(d.Release, p.Name+"/"+key)
		}
	}
	return nil, nil
}

// String is the schedule as one line: "1-2 a day, at most 10 a week, at
// 09:00"; with budgets: "post 1 a day · page 1-2 a day, at most 8 a week ·
// at 09:00".
func (s *Schedule) String() string {
	when := fmt.Sprintf("at %02d:%02d", s.Hour, s.Minute)
	if len(s.Days) < 7 {
		var names []string
		for _, n := range []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"} {
			if s.Days[weekdays[n]] {
				names = append(names, n)
			}
		}
		when += " on " + strings.Join(names, ", ")
	}
	if !s.split && len(s.Budgets) == 1 {
		b := s.Budgets[0]
		out := b.count() + ", " + when
		if !slices.Equal(b.Kinds, DefaultReleaseKinds) {
			out += " (" + strings.Join(b.Kinds, ", ") + ")"
		}
		return out
	}
	var parts []string
	for _, b := range s.Budgets {
		parts = append(parts, strings.Join(b.Kinds, ", ")+" "+b.count())
	}
	return strings.Join(append(parts, when), " · ")
}

// count is "1-2 a day, at most 10 a week".
func (b *Budget) count() string {
	n := strconv.Itoa(b.Min)
	if b.Max != b.Min {
		n += "-" + strconv.Itoa(b.Max)
	}
	out := n + " a day"
	if b.Week > 0 {
		out += fmt.Sprintf(", at most %d a week", b.Week)
	}
	return out
}

// Capacity is how many outputs of kind's budget day releases: 0 on a day
// off, else a number from Min to Max drawn from the budget's seed and the
// date, so every call (and the shelf, and a test) gets the same one for the
// same day. 0 for a kind no budget takes.
func (s *Schedule) Capacity(kind string, day time.Time) int {
	b, err := s.slotBudget(kind)
	if err != nil {
		return 0
	}
	return s.capacity(b, day)
}

func (s *Schedule) capacity(b *Budget, day time.Time) int {
	if !s.Days[day.Weekday()] {
		return 0
	}
	if b.Max == b.Min {
		return b.Min
	}
	sum := sha256.Sum256([]byte(b.seed + "|" + day.Format("2006-01-02")))
	return b.Min + int(binary.BigEndian.Uint32(sum[:4])%uint32(b.Max-b.Min+1))
}

// releaseAt is day's release time in day's location.
func (s *Schedule) releaseAt(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), s.Hour, s.Minute, 0, 0, day.Location())
}

// dayKey and weekKey index the slots taken.
func dayKey(t time.Time) string  { return period.DayKey(t) }
func weekKey(t time.Time) string { return period.WeekKey(t) }

// Taken counts the release slots department key's outputs in kind's budget
// already hold, by local day and ISO week: each queued output on its
// planned day, each published one on its publish day (one that went out at
// once takes that day's slot too). Outputs of another budget's kinds hold
// none of these. skip is left out (an output being moved).
func (s *Schedule) Taken(list []*Output, key, kind, skip string, loc *time.Location) (days, weeks map[string]int) {
	days, weeks = map[string]int{}, map[string]int{}
	b, err := s.slotBudget(kind)
	if err != nil {
		return days, weeks
	}
	for _, o := range list {
		if o.Department != key || o.ID == skip || s.Budget(o.Kind) != b {
			continue
		}
		var at time.Time
		switch o.State {
		case StateQueued:
			at = o.Planned
		case StatePublished:
			at = o.Published
		default:
			continue
		}
		at = at.In(loc)
		days[dayKey(at)]++
		weeks[weekKey(at)]++
	}
	return days, weeks
}

// NextSlot is the first release time at or after now with a slot left in
// kind's budget: a day under its Capacity in a week under its cap. Today
// counts only before its release time. An error when no budget takes kind,
// or nothing is free within a year (a schedule whose weekdays never
// release).
func (s *Schedule) NextSlot(kind string, days, weeks map[string]int, now time.Time) (time.Time, error) {
	b, err := s.slotBudget(kind)
	if err != nil {
		return time.Time{}, err
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for i := 0; i < maxSlotDays; i++ {
		d := day.AddDate(0, 0, i)
		at := s.releaseAt(d)
		if at.Before(now) {
			continue
		}
		if days[dayKey(d)] >= s.capacity(b, d) {
			continue
		}
		if b.Week > 0 && weeks[weekKey(d)] >= b.Week {
			continue
		}
		return at, nil
	}
	return time.Time{}, fmt.Errorf("no release slot free in the next %d days (%s)", maxSlotDays, s)
}
