package viewer

import (
	"log"
	"time"

	"github.com/kacperwerema/dark-factory/internal/postmortem"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// PostmortemDefaultInterval is how often the viewer looks for post-mortem
// actions the timed default answers; the setting counts in days.
const PostmortemDefaultInterval = time.Hour

// watchPostmortemDefaults runs the owner's timed default until stop closes.
// Only the viewer holding viewer.json runs it, so a sandbox never writes
// the machine's retros.
func (s *Server) watchPostmortemDefaults(stop <-chan struct{}) {
	ticker := time.NewTicker(PostmortemDefaultInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		if !holdsViewerRecord() {
			continue
		}
		for i := range s.projects {
			s.runPostmortemDefault(&s.projects[i], time.Now())
		}
	}
}

// runPostmortemDefault refuses by default what proj's setting says is due
// now, and returns how many. Off, it reads the setting and nothing else.
func (s *Server) runPostmortemDefault(proj *tracker.Project, now time.Time) int {
	after, err := postmortem.LoadAfter(ciRootFor(proj), proj.Slug)
	if err != nil {
		log.Printf("postmortem: %s: timed default not run: %v", proj.Slug, err)
		return 0
	}
	if !after.On() {
		return 0
	}
	open, _ := openPostmortems(proj, now)
	var items []postmortemDefaultItem
	for _, it := range after.Due(open, now) {
		items = append(items, postmortemDefaultItem{File: it.File, ID: it.ID, Hash: it.Hash()})
	}
	if len(items) == 0 {
		return 0
	}
	res := s.defaultPostmortems(proj, items, postmortem.DefaultAuthor, "", postmortem.DefaultRunTag(now, true), now)
	log.Printf("postmortem: %s: the timed default refused %d action(s), skipped %d", proj.Slug, res.Refused, len(res.Skipped))
	return res.Refused
}
