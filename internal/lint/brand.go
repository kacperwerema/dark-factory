package lint

import (
	"github.com/kacperwerema/dark-factory/internal/brandprofile"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// brandFindings flags a brand profile (departments/brand.yaml) that breaks
// its schema, one finding per field: a broken profile reaches no briefing.
// A project without one hears nothing: the profile is optional.
func brandFindings(p *tracker.Project) []Finding {
	if p == nil || p.Root() == "" {
		return nil
	}
	_, ps, err := brandprofile.Load(p.Root())
	if err != nil {
		return nil
	}
	var out []Finding
	for _, pr := range ps {
		out = append(out, Finding{Where: brandprofile.File, Message: pr.String() + ": the briefings carry none of the profile until it is fixed", Fix: "fix the field (docs/brand-profile.md), then issue-cli brand check"})
	}
	return out
}
