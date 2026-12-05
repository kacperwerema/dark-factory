package viewer

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// handleSystems serves /systems (systems_wb.go) and
// /systems/<System>[/<Family>] (system_wb.go).
// rest is the route after the project prefix.
func (s *Server) handleSystems(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix, rest string) {
	issues, err := proj.LoadIssues()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	segs := splitSystemPath(strings.TrimPrefix(strings.TrimPrefix(rest, "systems"), "/"))
	if len(segs) == 0 {
		s.handleSystemsWb(w, proj, prefix, issues)
		return
	}

	wb := proj.LoadWorkflow().Workbench
	groups, _ := groupSystems(issues, wb)
	g := findSystem(groups, segs[0])
	var famKey string
	var fam *tracker.WorkbenchFamily
	if g != nil && len(segs) == 2 {
		if key, f, ok := g.Config.Family(segs[1]); ok {
			famKey, fam = key, &f
		}
	}
	if g == nil || len(segs) > 2 || (len(segs) == 2 && fam == nil) {
		s.handleSystemsWbNotFound(w, proj, prefix, issues, strings.Join(segs, " / "))
		return
	}
	s.handleSystemWb(w, proj, prefix, issues, g, famKey, fam)
}

// splitSystemPath splits "AI/Play%20calls" into its unescaped segments.
func splitSystemPath(p string) []string {
	var out []string
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg == "" {
			continue
		}
		if u, err := url.PathUnescape(seg); err == nil {
			seg = u
		}
		out = append(out, seg)
	}
	return out
}
