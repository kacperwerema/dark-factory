package reel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
)

// templateBounds are the kit's defaults with the bundled reel template's
// reel.json qa: laid over them: the Video department's reel rules
// (docs/reels.md#qa), as every reel made with a fresh reel init gets them.
func templateBounds(t *testing.T) Bounds {
	t.Helper()
	data, err := templates.FS.ReadFile("reel/" + TemplateConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, TemplateConfigFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadTemplate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.QA == nil {
		t.Fatal("the bundled reel.json has no qa: block: the reel rules ship as its bounds")
	}
	b := DefaultBounds()
	b.Apply(c.QA, "template")
	return b
}

// rulesReel is a reel the rules pass: two narrated clip scenes at 2.1
// words/s, then a last scene held 3.5 s after the last word, with the AI
// label over it all. With cta the last scene is the end card (a still the
// template draws on purpose); without, a clip with the punchline as its
// title.
func rulesReel(cta bool) (Measured, *Plan) {
	p := &Plan{FPS: 30, Duration: 10, Label: &PlanLabel{Text: "AI voice and video", Box: Box{X: 80, Y: 240, W: 400, H: 60}}}
	var speech []Span
	for i, id := range []string{"a", "b"} {
		at := float64(i) * 4
		ws := paced(5, 2.1, at+0.1)
		p.Scenes = append(p.Scenes, PlanScene{ID: id, Start: at, Duration: 4,
			Clips:     []PlanClip{{Source: SourceOwner, File: "media/" + id + ".mp4", Frames: 120}},
			Narration: &PlanNarration{Words: ws}})
		box := captionBox("w w w w w", PlanCaptions{Position: "lower", FontSize: 64}, nil, Formats[0])
		p.Cues = append(p.Cues, Cue{Scene: id, Text: "w w w w w", Start: ws[0].Start, End: ws[len(ws)-1].End, From: 0, To: len(ws) - 1, Box: box})
		speech = append(speech, Span{ws[0].Start, ws[len(ws)-1].End})
	}
	last := PlanScene{ID: "c", Start: 8, Duration: 2, Text: "The punchline", Clips: []PlanClip{{Source: SourceOwner, File: "media/c.mp4", Frames: 60}}}
	if cta {
		last = PlanScene{ID: "c", Start: 8, Duration: 2, Role: "cta"}
		p.CTA.Text = "The punchline"
	}
	p.Scenes = append(p.Scenes, last)
	m := Measured{
		Probe:    Probe{Duration: 10.01, Width: 1080, Height: 1920, SARNum: 1, SARDen: 1, HasVideo: true, HasAudio: true},
		Loudness: -14.2,
		Speech:   speech,
	}
	return m, p
}

// AC2: with the bundled template's bounds, reel qa fails a reel whose last
// second is frozen, whose voice is off the pace band, or that has no AI
// label; a reel that keeps the rules passes, its still end card included.
func TestReelQAChecksTheDefaultRules(t *testing.T) {
	b := templateBounds(t)
	for _, k := range []string{"pace_min_wps", "pace_max_wps", "pace_step_wps", "still_seconds", "end_tail_seconds", "end_text", "ai_label"} {
		if b.From[k] != "template" {
			t.Errorf("%s comes from %q, not the template's qa:", k, b.From[k])
		}
	}
	for _, cta := range []bool{true, false} {
		m, p := rulesReel(cta)
		if cta {
			m.Frozen = []Span{{8.6, 10}} // the end card stands still once it has sprung in
		}
		if f := failed(Judge(m, p, p, b)); len(f) > 0 {
			t.Fatalf("a reel that keeps the rules (cta %v) fails %v: %+v", cta, f, Judge(m, p, p, b))
		}
	}
	for _, c := range []struct {
		name, check, detail string
		bend                func(*Measured, *Plan)
	}{
		{"the last second frozen", CheckFrozen, "frozen 9.00-10.00 s", func(m *Measured, p *Plan) { m.Frozen = []Span{{9, 10}} }},
		{"half a second frozen mid-reel", CheckFrozen, "frozen 2.00-2.50 s", func(m *Measured, p *Plan) { m.Frozen = []Span{{2, 2.5}} }},
		{"a voice too fast", CheckPace, "words/s is outside 1.8-2.5", func(m *Measured, p *Plan) {
			p.Scenes[1].Narration = &PlanNarration{Words: paced(5, 3.0, 4.1)}
		}},
		{"a jump in pace", CheckPace, "step 0.3", func(m *Measured, p *Plan) {
			p.Scenes[1].Narration = &PlanNarration{Words: paced(5, 2.45, 4.1)}
		}},
		{"no AI label", CheckAILabel, "no label over the reel", func(m *Measured, p *Plan) { p.Label = nil }},
		{"no end text", CheckEnding, "shows no text of its own", func(m *Measured, p *Plan) { p.Scenes[2].Text = "" }},
		{"no hold after the last word", CheckEnding, "end_tail_seconds", func(m *Measured, p *Plan) {
			p.Scenes[1].Narration = &PlanNarration{Words: paced(5, 2.1, 7.0)}
			p.Scenes[1].Duration, p.Scenes[2].Start, p.Scenes[2].Duration = 6, 10, 0.5
			p.Duration, m.Probe.Duration = 10.5, 10.51
		}},
	} {
		m, p := rulesReel(false)
		c.bend(&m, p)
		var got *Check
		for _, ch := range Judge(m, p, p, b) {
			if ch.Name == c.check {
				got = &ch
			}
		}
		if got == nil || got.OK || !strings.Contains(strings.Join(got.Details, "\n"), c.detail) {
			t.Errorf("%s: %s = %+v", c.name, c.check, got)
		}
		// The kit's own defaults let the same reel through: the template's
		// qa: is what holds the rule.
		for _, ch := range Judge(m, p, p, DefaultBounds()) {
			if ch.Name == c.check && !ch.OK {
				t.Errorf("%s: the kit's defaults already fail %s: %+v", c.name, c.check, ch)
			}
		}
	}
}
