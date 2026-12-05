package viewer

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/leadstate"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The lead respawn: a lead whose CLI exited leaves its pane a bare shell
// (the wrapper drops to the login shell), its session up and its tick dead
// with it, so nothing inside the lead can notice. On 2026-11-29 that cost
// the night. Every LeadRespawnPoll the viewer looks at each project's CEO
// and department leads; a pane that has been a bare shell for
// LeadRespawnAfter gets a fresh lead, started as the Start CEO button does
// (spawnLead: the brief carries the handoff note and the state), its first
// prompt saying when and how the old one exited. At most one per lead per
// LeadRespawnGap, counted from the respawns recorded in the lead's state
// (leadstate.Store.Respawns), so a viewer restart doesn't reset it. A lead
// closed on purpose (lead flush close, tmux kill-session) has no session
// and is left alone. Only the viewer holding viewer.json respawns, as only
// it sweeps sessions.

var (
	LeadRespawnPoll  = 30 * time.Second
	LeadRespawnAfter = 2 * time.Minute
	LeadRespawnGap   = 30 * time.Minute
)

// Seams for tests: the pane looks and the start.
var (
	leadHasSession = agentrun.HasSession
	leadBareShell  = func(target string) bool { return agentrun.BareShell(target) }
	respawnLead    = func(proj *tracker.Project, deptKey, preface string) (DispatchResponse, int) {
		return spawnLeadWith(proj, deptKey, "", preface)
	}
)

// leadRespawner remembers since when each lead's pane has been a bare shell.
type leadRespawner struct {
	mu        sync.Mutex
	bareSince map[string]time.Time
}

func newLeadRespawner() *leadRespawner {
	return &leadRespawner{bareSince: map[string]time.Time{}}
}

// watchLeads looks on a tick until stop closes.
func (s *Server) watchLeads(stop <-chan struct{}) {
	r := newLeadRespawner()
	ticker := time.NewTicker(LeadRespawnPoll)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		if holdsViewerRecord() {
			r.sweep(s.projects, time.Now())
		}
	}
}

// deadLead is one lead the sweep looks at.
type deadLead struct {
	name, deptKey string
}

// projectLeads are proj's CEO and its department leads.
func projectLeads(proj *tracker.Project) []deadLead {
	leads := []deadLead{{name: tracker.LeadSessionName(proj)}}
	for _, d := range proj.Departments {
		leads = append(leads, deadLead{name: tracker.DepartmentLeadName(proj, d.Name), deptKey: tracker.DepartmentKey(d.Name)})
	}
	return leads
}

// sweep respawns every lead whose pane has been a bare shell for
// LeadRespawnAfter and that was not respawned within LeadRespawnGap; it
// returns the leads it started.
func (r *leadRespawner) sweep(projects []tracker.Project, now time.Time) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var started []string
	for i := range projects {
		proj := &projects[i]
		for _, l := range projectLeads(proj) {
			key := proj.Slug + "/" + l.name
			target := agentrun.Target(proj, l.name)
			if !leadHasSession(target) || !leadBareShell(target) {
				delete(r.bareSince, key)
				continue
			}
			since, seen := r.bareSince[key]
			if !seen {
				r.bareSince[key] = now
				log.Printf("lead respawn: %s: %s is a bare shell: the lead exited; a fresh one starts in %s", proj.Slug, l.name, LeadRespawnAfter)
				continue
			}
			if now.Sub(since) < LeadRespawnAfter {
				continue
			}
			st, _ := leadstate.Load(l.name)
			if last, ok := st.LastRespawn(); ok && now.Sub(last.At) < LeadRespawnGap {
				continue
			}
			if r.respawn(proj, l, now) {
				started = append(started, l.name)
			}
			delete(r.bareSince, key)
		}
	}
	return started
}

// respawn starts a fresh lead in l's place and records it in its state.
func (r *leadRespawner) respawn(proj *tracker.Project, l deadLead, now time.Time) bool {
	rec := leadstate.Respawn{At: now}
	if e, ok := leadstate.LastExit(l.name); ok {
		rec.Exit = &e
	}
	resp, code := respawnLead(proj, l.deptKey, respawnPreface(proj, l.name, rec.Exit))
	rec.Status = resp.Status
	if code != 200 || resp.Status == "error" {
		rec.Status = "error"
		rec.Detail = respawnError(resp)
	}
	// Loaded again: the start took a while, and the fresh lead may have
	// written its state already.
	st, _ := leadstate.Load(l.name)
	st.Respawned(rec)
	if err := st.Save(l.name); err != nil {
		log.Printf("lead respawn: %s: %s: recording the respawn: %v", proj.Slug, l.name, err)
	}
	if rec.Status == "error" {
		log.Printf("lead respawn: %s: %s did not start: %s (next try in %s)", proj.Slug, l.name, rec.Detail, LeadRespawnGap)
		return false
	}
	log.Printf("lead respawn: %s: started a fresh %s (%s)", proj.Slug, l.name, resp.Status)
	return true
}

// respawnError is a failed start's last error step.
func respawnError(resp DispatchResponse) string {
	for i := len(resp.Steps) - 1; i >= 0; i-- {
		if s := resp.Steps[i]; s.Status == "error" {
			return strings.TrimSpace(s.Name + " " + s.Detail)
		}
	}
	return "the start failed"
}

// respawnPreface opens a respawned lead's first prompt: the previous lead
// exited, when and with what status, and what to do first.
func respawnPreface(proj *tracker.Project, name string, exit *leadstate.Exit) string {
	how := "its exit left no trail (the session's wrapper was killed, or it started before the trail existed)"
	if exit != nil {
		how = "it exited at " + exit.Line()
	}
	return fmt.Sprintf("Respawned: the previous %s exited and its pane sat as a bare shell, so the viewer started you in its place. %s. Anything the owner typed into that pane went to the shell, not to the lead: ask them to repeat what is still open. Start your background tick again, read %s and %s, and go on from the handoff below.\n\n",
		name, upperFirst(how), tracker.InjectProject(proj, "issue-cli lead state"), "the newest sessions/ note")
}
