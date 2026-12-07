package outputs

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// StaleQueued is how long a queued output may sit past its planned time,
// unreleased, before lint warns: the site's daily build or the lead's
// release didn't happen.
const StaleQueued = 48 * time.Hour

// Queue puts an approved output in its department's publishing queue with a
// planned release time: at when given, else the next free slot of the
// department's release: schedule (a department without one needs at).
// Queuing a queued output again moves it to at, or keeps its time and only
// records link when at is zero. link is the URL it will have once live.
func Queue(p *tracker.Project, id string, at time.Time, link, by string, now time.Time) (*Output, error) {
	list, _ := Load(p)
	o, err := Find(list, id)
	if err != nil {
		return nil, err
	}
	if o.State != StateApproved && o.State != StateQueued {
		return nil, fmt.Errorf("output %s is %s, not approved: only an approved output is queued (the owner approves it first: issue-cli output review %s approve --quote \"<the owner's words>\")", o.ID, o.State, shortID(o.ID))
	}
	if link = strings.TrimSpace(link); link != "" {
		if err := CheckURL(link); err != nil {
			return nil, err
		}
	}
	if at.IsZero() && o.State == StateQueued {
		at = o.Planned
	}
	if at.IsZero() {
		s, err := ScheduleFor(p, o.Department)
		if err != nil {
			return nil, fmt.Errorf("%s's release schedule in projects.yaml: %w", DepartmentName(p, o.Department), err)
		}
		if s == nil {
			return nil, fmt.Errorf("%s has no release: schedule in projects.yaml: give the date with --at YYYY-MM-DD[THH:MM], or add one (docs/departments.md#publishing-queue)", DepartmentName(p, o.Department))
		}
		days, weeks := s.Taken(list, o.Department, o.Kind, o.ID, now.Location())
		if at, err = s.NextSlot(o.Kind, days, weeks, now); err != nil {
			return nil, err
		}
	}
	e := Event{Op: OpQueue, ID: o.ID, Date: now.UTC().Format(time.RFC3339Nano), At: at.Format(time.RFC3339), URL: link, By: by}
	if err := Append(p, e); err != nil {
		return nil, fmt.Errorf("recording the queue: %w", err)
	}
	list, _ = Load(p)
	return Find(list, o.ID)
}

// Unqueue takes a queued output out of the queue, back to approved.
func Unqueue(p *tracker.Project, id, by string, now time.Time) (*Output, error) {
	list, _ := Load(p)
	o, err := Find(list, id)
	if err != nil {
		return nil, err
	}
	if o.State != StateQueued {
		return nil, fmt.Errorf("output %s is %s, not queued", o.ID, o.State)
	}
	if err := Append(p, Event{Op: OpUnqueue, ID: o.ID, Date: now.UTC().Format(time.RFC3339Nano), By: by}); err != nil {
		return nil, fmt.Errorf("recording the unqueue: %w", err)
	}
	list, _ = Load(p)
	return Find(list, o.ID)
}

// Queued is the queued outputs of dept ("" all), by planned time.
func Queued(list []*Output, dept string) []*Output {
	out := Select(list, Filter{Department: dept, State: StateQueued})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Planned.Before(out[j].Planned) })
	return out
}

// Due is the queued outputs whose planned time has passed, by planned time.
func Due(list []*Output, now time.Time) []*Output {
	var out []*Output
	for _, o := range Queued(list, "") {
		if !o.Planned.After(now) {
			out = append(out, o)
		}
	}
	return out
}

// DueByDepartment counts the due outputs per department key.
func DueByDepartment(list []*Output, now time.Time) map[string]int {
	out := map[string]int{}
	for _, o := range Due(list, now) {
		out[o.Department]++
	}
	return out
}

// Held is a due output the release left queued, and why.
type Held struct {
	Output *Output `json:"output"`
	Why    string  `json:"why"`
}

// Verify reports whether a URL is live; nil is live.
type Verify func(url string) error

// Release marks every due queued output of dept ("" all) published, dated
// its planned time, with its URL: the going out happened at the site (a post
// dated for that day, or the CMS's own schedule), the release records it.
// One with no URL, or whose URL verify refuses (nil verify checks nothing),
// stays queued and is returned in held. dry reports without writing.
func Release(p *tracker.Project, dept string, verify Verify, by string, now time.Time, dry bool) (released []*Output, held []Held, err error) {
	list, _ := Load(p)
	for _, o := range Due(list, now) {
		if dept != "" && o.Department != dept {
			continue
		}
		if o.URL == "" {
			held = append(held, Held{Output: o, Why: fmt.Sprintf("no URL: issue-cli output queue %s --url <its link> (keeps its date)", shortID(o.ID))})
			continue
		}
		if verify != nil {
			if verr := verify(o.URL); verr != nil {
				held = append(held, Held{Output: o, Why: fmt.Sprintf("%s not live yet: %v (the site's daily build ran?)", o.URL, verr)})
				continue
			}
		}
		if dry {
			released = append(released, o)
			continue
		}
		e := Event{Op: OpPublish, ID: o.ID, Date: o.Planned.UTC().Format(time.RFC3339Nano), URL: o.URL, By: by}
		if err := Append(p, e); err != nil {
			return released, held, fmt.Errorf("recording the release of %s: %w", o.ID, err)
		}
		released = append(released, o)
	}
	if dry || len(released) == 0 {
		return released, held, nil
	}
	fresh, _ := Load(p)
	for i, o := range released {
		if f, ferr := Find(fresh, o.ID); ferr == nil {
			released[i] = f
		}
	}
	return released, held, nil
}

// shortID is an id's last part (o-20261030-a1b2 → a1b2).
func shortID(id string) string {
	if i := strings.LastIndex(id, "-"); i >= 0 {
		return id[i+1:]
	}
	return id
}
