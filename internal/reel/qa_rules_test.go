package reel

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// strictBounds are a project's reels/qa.json with an owner's reel rules:
// an even voice, short freezes caught, a picture that moves to the end, a
// held ending with its own text, the AI label on every reel.
func strictBounds(t *testing.T) Bounds {
	t.Helper()
	path := filepath.Join(t.TempDir(), "qa.json")
	if err := os.WriteFile(path, []byte(`{"pace_min_wps": 1.8, "pace_max_wps": 2.5, "pace_step_wps": 0.3,
		"still_seconds": 0.4, "still_noise": 0.003, "still_end": false,
		"end_tail_seconds": 0.8, "end_text": true, "ai_label": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	o, err := LoadQABounds(path)
	if err != nil {
		t.Fatal(err)
	}
	b := DefaultBounds()
	b.Apply(o, ProjectQAFile)
	return b
}

// paced is n words spoken at wps words a second from at.
func paced(n int, wps, at float64) []Word {
	span := float64(n) / wps
	step := span / float64(n)
	var ws []Word
	for i := 0; i < n; i++ {
		ws = append(ws, Word{Word: "w", Start: at + float64(i)*step, End: at + float64(i+1)*step})
	}
	return ws
}

// pacedPlan is a plan of one narrated scene per pace, 6 s each.
func pacedPlan(paces ...float64) *Plan {
	p := &Plan{FPS: 30}
	for i, wps := range paces {
		at := float64(i) * 6
		ws := paced(11, wps, at+0.1)
		if wps == 0 {
			ws = paced(2, 2, at+0.1)
		}
		p.Scenes = append(p.Scenes, PlanScene{ID: string(rune('a' + i)), Start: at, Duration: 6, Narration: &PlanNarration{Words: ws}})
	}
	p.Duration = float64(len(paces)) * 6
	return p
}

// AC1: words/s per scene from the word timings; a jump between neighbours
// over the step, or a pace outside the band, fails.
func TestVoicePace(t *testing.T) {
	strict := strictBounds(t)
	for _, c := range []struct {
		name     string
		p        *Plan
		b        Bounds
		ok       bool
		measured string
		detail   string
	}{
		{"even", pacedPlan(2.0, 2.2, 2.1), strict, true, "a 2.00, b 2.20, c 2.10 words/s", ""},
		{"2.44 -> 1.41", pacedPlan(2.44, 1.41), strict, false, "a 2.44, b 1.41 words/s", "scene a → b: 2.44 → 1.41 words/s (-1.03, step 0.3)"},
		{"1.41 is under the band", pacedPlan(2.44, 1.41), strict, false, "", "scene b: 1.41 words/s is outside 1.8-2.5"},
		{"2.44 is inside the band", pacedPlan(2.44, 2.3), strict, true, "", ""},
		{"a short scene breaks no chain", pacedPlan(2.0, 0, 2.2), strict, true, "a 2.00, b – (2 words), c 2.20 words/s", ""},
		{"the kit's defaults: no step", pacedPlan(2.44, 1.41), DefaultBounds(), true, "", ""},
		{"the kit's band", pacedPlan(2.0, 7.0), DefaultBounds(), false, "", "scene b: 7.00 words/s is outside 1-6"},
		{"no narration", &Plan{Scenes: []PlanScene{{ID: "a", Duration: 3}}}, strict, true, "no narration", ""},
	} {
		got := judgePace(c.p, c.b)
		if got.OK != c.ok || !strings.Contains(got.Measured, c.measured) || !strings.Contains(strings.Join(got.Details, "\n"), c.detail) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

// AC2: still_seconds and still_noise reach freezedetect; with still_end
// off the last scene counts, card or not.
func TestFrozenNoiseAndTheLastScene(t *testing.T) {
	strict := strictBounds(t)
	p := &Plan{Width: 1080, Height: 1920}
	if got := pictureFilter(p, strict); !strings.HasSuffix(got, "freezedetect=n=0.003:d=0.4") {
		t.Errorf("filter = %q", got)
	}
	_, base := goodCase() // scenes a 0-4 s, b 4-8 s (no clips: a title card)
	video := withClip(base, "media/a.mp4")
	cta := withClip(base, "media/a.mp4")
	cta.Scenes[1].Role = "cta"
	cta.Scenes[1].Clips = []PlanClip{{File: "media/b.mp4", Frames: 120}}
	for _, c := range []struct {
		name   string
		p      *Plan
		b      Bounds
		frozen Span
		ok     bool
	}{
		{"0.5 s in a clip, the kit's 2 s", video, DefaultBounds(), Span{1, 1.5}, true},
		{"0.5 s in a clip, 0.4 s", video, strict, Span{1, 1.5}, false},
		{"the last frame of a title card, the kit's", video, DefaultBounds(), Span{7, 8}, true},
		{"the last frame of a title card, still_end off", video, strict, Span{7.5, 8}, false},
		{"the cta's last frame, the kit's", cta, DefaultBounds(), Span{7, 8}, true},
		{"the cta's last frame, still_end off", cta, strict, Span{7.5, 8}, false},
		{"a held card that isn't last", video, strict, Span{4.5, 5}, true},
	} {
		m, _ := goodCase()
		m.Frozen = []Span{c.frozen}
		if c.name == "a held card that isn't last" {
			q := *video
			q.Scenes = append(append([]PlanScene(nil), video.Scenes...), PlanScene{ID: "c", Start: 8, Duration: 4, Clips: []PlanClip{{File: "c.mp4", Frames: 120}}})
			c.p = &q
		}
		if got := judgeFrozen(m, c.p, c.b); got.OK != c.ok {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

// thumb is a flat ThumbSide x ThumbSide frame of grey v, with a bar of
// grey bar across its top rows.
func thumb(v, bar byte) []byte {
	px := bytes.Repeat([]byte{v}, ThumbSide*ThumbSide)
	for i := 0; i < ThumbSide*4; i++ {
		px[i] = bar
	}
	return px
}

// AC3: one file in two scenes fails; so do two files whose frames are
// near-identical; cuts of one shot inside a scene don't.
func TestRepeatedShot(t *testing.T) {
	_, p := goodCase()
	two := func(a, b string) *Plan {
		q := *p
		q.Scenes = append([]PlanScene(nil), p.Scenes...)
		q.Scenes[0].Clips = []PlanClip{{File: "/r/media/" + a}}
		q.Scenes[1].Clips = []PlanClip{{File: "/r/media/" + b}}
		return &q
	}
	shots := func(a, b []byte, fa, fb string) []Shot {
		return []Shot{{Scene: "a", File: "/r/media/" + fa, At: 1, Pixels: a}, {Scene: "b", File: "/r/media/" + fb, At: 2, Pixels: b}}
	}
	for _, c := range []struct {
		name   string
		p      *Plan
		shots  []Shot
		b      Bounds
		ok     bool
		detail string
	}{
		{"one file twice", two("k4.mp4", "k4.mp4"), nil, DefaultBounds(), false, "scene b plays k4.mp4 again, already in scene a: every shot once"},
		{"near-identical frames", two("k1.mp4", "k9.mp4"), shots(thumb(120, 30), thumb(122, 30), "k1.mp4", "k9.mp4"), DefaultBounds(), false, "scene a (k1.mp4 at 1.00 s) and scene b (k9.mp4 at 2.00 s) show near-identical frames (difference 0.006"},
		{"other shots", two("k1.mp4", "k9.mp4"), shots(thumb(120, 30), thumb(40, 200), "k1.mp4", "k9.mp4"), DefaultBounds(), true, ""},
		{"flat frames of other colours", two("k1.mp4", "k9.mp4"), shots(thumb(200, 200), thumb(60, 60), "k1.mp4", "k9.mp4"), DefaultBounds(), true, ""},
		{"no frame comparison", two("k1.mp4", "k9.mp4"), shots(thumb(120, 30), thumb(120, 30), "k1.mp4", "k9.mp4"), func() Bounds { b := DefaultBounds(); b.RepeatDifference = -1; return b }(), true, ""},
	} {
		m, _ := goodCase()
		m.Shots = c.shots
		if c.b.RepeatDifference < 0 {
			m.Shots = nil
		}
		got := judgeRepeated(m, c.p, c.b)
		if got.OK != c.ok || !strings.Contains(strings.Join(got.Details, "\n"), c.detail) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	// Three cuts of one shot in one scene are one shot.
	q := two("k1.mp4", "k9.mp4")
	q.Scenes[0].Clips = []PlanClip{{File: "/r/k1.mp4"}, {File: "/r/k1.mp4", From: 30}}
	m, _ := goodCase()
	m.Shots = []Shot{{Scene: "a", File: "/r/k1.mp4", Pixels: thumb(1, 1)}, {Scene: "a", File: "/r/k1.mp4", Pixels: thumb(1, 1)}}
	if got := judgeRepeated(m, q, DefaultBounds()); !got.OK || got.Measured != "none in 3 clips" {
		t.Errorf("cuts of one shot: %+v", got)
	}
	// A frame that couldn't be read is a warning, not a fail.
	m.Shots = []Shot{{Scene: "a", File: "/r/k1.mp4", Err: "no frame"}}
	if got := judgeRepeated(m, q, DefaultBounds()); !got.OK || len(got.Warnings) != 1 {
		t.Errorf("unread frame: %+v", got)
	}
}

// fade is momentary loudness readings over the last 2 s of a reel of
// length end: level until 1 s before the end, then down to last.
func fade(end, level, last float64) []Loud {
	var out []Loud
	for t := end - 2; t <= end+0.001; t += 0.1 {
		m := level
		if t > end-1 {
			m = level + (last-level)*(t-(end-1))
		}
		out = append(out, Loud{T: t, M: m})
	}
	return out
}

// AC4: the tail after the last word, the last scene's own text clear of the
// captions, and music that fades out.
func TestEnding(t *testing.T) {
	strict := strictBounds(t)
	base := func() (Measured, *Plan) {
		m, p := goodCase() // the last word ends at 4.9 s of 8
		p.Scenes[1].Role = "cta"
		p.CTA = CTA{Text: "Orchard plans it."}
		p.Music = &PlanMusic{File: "bed.mp3"}
		m.Momentary = fade(8, -14, -32)
		return m, p
	}
	for _, c := range []struct {
		name   string
		edit   func(*Measured, *Plan)
		b      Bounds
		ok     bool
		detail string
	}{
		{"holds, has text, fades", nil, strict, true, ""},
		{"0.5 s after the last word", func(m *Measured, p *Plan) { p.Duration, m.Probe.Duration = 5.4, 5.4; m.Momentary = fade(5.4, -14, -32) }, strict, false, "the last word ends at 4.90 s, 0.50 s before the reel ends at 5.40 s: lengthen scene b's duration by 0.30 s"},
		{"0.5 s, the kit's 0.3", func(m *Measured, p *Plan) { p.Duration, m.Probe.Duration = 5.4, 5.4; m.Momentary = fade(5.4, -14, -32) }, DefaultBounds(), true, ""},
		{"only captions at the end", func(m *Measured, p *Plan) { p.Scenes[1].Role = "item" }, strict, false, "scene b, the last, shows no text of its own, only captions"},
		{"a title at the end", func(m *Measured, p *Plan) { p.Scenes[1].Role, p.Scenes[1].Text = "item", "Done." }, strict, true, ""},
		{"a title over a phone is not drawn", func(m *Measured, p *Plan) {
			p.Scenes[1].Role, p.Scenes[1].Text = "item", "Done."
			p.Scenes[1].Clips = []PlanClip{{Source: SourceAppRecording, File: "app.mp4"}}
		}, strict, false, "shows no text of its own"},
		{"a stamp on the captions", func(m *Measured, p *Plan) {
			p.Scenes[1].Role = "item"
			p.Scenes[1].Stamps = []PlanStamp{{Text: "NO", Box: p.Cues[1].Box}}
		}, strict, false, `stamp "NO" in scene b sits on the caption "One two."`},
		{"a stamp clear of them", func(m *Measured, p *Plan) {
			p.Scenes[1].Role = "item"
			p.Scenes[1].Stamps = []PlanStamp{{Text: "NO", Box: Box{X: 200, Y: 400, W: 400, H: 200}}}
		}, strict, true, ""},
		{"the music cut", func(m *Measured, p *Plan) { m.Momentary = fade(8, -14, -15) }, strict, false, "the music is cut, not faded out"},
		{"the music cut, fade check off", func(m *Measured, p *Plan) { m.Momentary = fade(8, -14, -15) }, func() Bounds { b := strict; b.FadeDrop = 0; return b }(), true, ""},
		{"no music", func(m *Measured, p *Plan) { p.Music = nil; m.Momentary = fade(8, -14, -15) }, strict, true, ""},
		{"ends in silence", func(m *Measured, p *Plan) { m.Momentary = append(fade(8, -14, -15), Loud{T: 8.05, M: -120.7}) }, strict, true, ""},
	} {
		m, p := base()
		if c.edit != nil {
			c.edit(&m, p)
		}
		got := judgeEnding(m, p, p, c.b)
		if got.OK != c.ok || !strings.Contains(strings.Join(got.Details, "\n"), c.detail) || got.Measured == "" {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestParseMomentary(t *testing.T) {
	const out = "[Parsed_ebur128_0 @ 0xa6] t: 0.0999773  TARGET:-23 LUFS    M:-120.7 S:-120.7     I: -70.0 LUFS       LRA:   0.0 LU\n" +
		"[Parsed_ebur128_0 @ 0xa6] t: 2.999977   TARGET:-23 LUFS    M: -34.7 S: -23.1     I: -22.8 LUFS       LRA:  20.0 LU\n" +
		"[Parsed_ebur128_0 @ 0xa6] Summary:\n\n  Integrated loudness:\n    I:         -22.8 LUFS\n"
	got := ParseMomentary(out)
	if len(got) != 2 || got[0].M != -120.7 || got[1] != (Loud{2.999977, -34.7}) {
		t.Errorf("momentary = %+v", got)
	}
	if l, err := ParseLoudness(out); err != nil || l != -22.8 {
		t.Errorf("the summary next to frame lines = %g, %v", l, err)
	}
}

// AC5: the label over the whole reel when it has AI clips (every reel with
// ai_label), inside the frame; a warning when a format's crop cuts into an
// AI clip's watermark.
func TestAILabel(t *testing.T) {
	plan := func(format string, label bool) *Plan {
		_, p := goodCase()
		f, _ := LookupFormat(format)
		p.Format, p.Width, p.Height = f.Name, f.Width, f.Height
		p.Scenes = append([]PlanScene(nil), p.Scenes...)
		p.Scenes[0].Clips = []PlanClip{{Source: SourceAI, AIGenerated: true, File: "/r/kling.mp4"}, {Source: SourceAI, AIGenerated: true, File: "/r/kling.mp4", From: 30}}
		if label {
			p.Label = &PlanLabel{Text: "AI voice and video", Box: Box{X: 60, Y: 100, W: 340, H: 61}}
		}
		return p
	}
	kling := map[string]ClipSize{"/r/kling.mp4": {W: 720, H: 1280}}
	for _, c := range []struct {
		name     string
		p        *Plan
		sizes    map[string]ClipSize
		b        Bounds
		ok       bool
		detail   string
		warnings int
		warning  string
	}{
		{"9:16 with its label", plan("9:16", true), kling, DefaultBounds(), true, "", 0, ""},
		{"no label", plan("9:16", false), kling, DefaultBounds(), false, "no label over the reel: 1 AI clip(s) (kling.mp4) carry their own badge only while they play", 0, ""},
		{"4:5 crops the watermark", plan("4:5", true), kling, DefaultBoundsFor(Formats[1]), true, "", 1, "scene a: kling.mp4 (720x1280) is cropped to the 1080x1350 frame (format 4:5), 0% off each side and 15% off the top and the bottom, into its watermark"},
		{"1:1 too", plan("1:1", true), kling, DefaultBoundsFor(Formats[2]), true, "", 1, "format 1:1"},
		{"a 4:5 clip in 4:5", plan("4:5", true), map[string]ClipSize{"/r/kling.mp4": {W: 1080, H: 1350}}, DefaultBoundsFor(Formats[1]), true, "", 0, ""},
		{"a label off the frame", func() *Plan { p := plan("4:5", true); p.Label.Box.X = 900; return p }(), kling, DefaultBoundsFor(Formats[1]), false, "runs off the 1080x1350 frame (format 4:5)", 1, ""},
		{"an unread size", plan("4:5", true), map[string]ClipSize{"/r/kling.mp4": {Err: "ffprobe failed"}}, DefaultBounds(), true, "", 1, "no size for kling.mp4"},
	} {
		m, _ := goodCase()
		m.ClipSizes = c.sizes
		got := judgeAILabel(m, c.p, c.p, c.b)
		if got.OK != c.ok || !strings.Contains(strings.Join(got.Details, "\n"), c.detail) || len(got.Warnings) != c.warnings || !strings.Contains(strings.Join(got.Warnings, "\n"), c.warning) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	// No AI clips: no label needed, unless the project asks every reel.
	m, p := goodCase()
	if got := judgeAILabel(m, p, p, DefaultBounds()); !got.OK || got.Measured != "no AI clips" {
		t.Errorf("no AI clips: %+v", got)
	}
	if got := judgeAILabel(m, p, p, strictBounds(t)); got.OK || !strings.Contains(strings.Join(got.Details, " "), "the project asks every reel for one (ai_label)") {
		t.Errorf("ai_label without a label: %+v", got)
	}
}

// AC6: the report says how much of the reel each check sampled.
func TestReportStatesSampling(t *testing.T) {
	m, p := goodCase()
	p.FPS = 30
	m.Shots = []Shot{{Scene: "a", Pixels: thumb(1, 1)}, {Scene: "b", Pixels: thumb(9, 9)}}
	r := &Report{File: "reel.mp4", Checks: Judge(m, p, p, DefaultBounds()), Sampling: sampling(m, p)}
	const want = "every frame at 30 fps, 240 frames (black-frames, frozen-frames); 1 frame per clip from its own file, 2 frames (repeated-shot); loudness every 0.1 s (loudness, ending)"
	if r.Sampling != want {
		t.Errorf("sampling = %q", r.Sampling)
	}
	if s := r.Summary(); !strings.Contains(s, "Sampling: "+want) {
		t.Errorf("summary lacks the sampling:\n%s", s)
	}
	if md := r.Markdown(); !strings.Contains(md, "Sampling: "+want) {
		t.Errorf("markdown lacks the sampling:\n%s", md)
	}
	m.Shots = nil
	if s := sampling(m, p); !strings.Contains(s, "no frames compared (repeated-shot compares files only)") {
		t.Errorf("no shots: %q", s)
	}
}

// AC7: a project's reels/qa.json overrides the kit's default, and a
// template's and a storyboard's qa: override it in turn.
func TestProjectBoundsOverrideTheDefaults(t *testing.T) {
	b := strictBounds(t)
	if b.PaceStep != 0.3 || b.StillSeconds != 0.4 || b.StillNoise != 0.003 || b.StillEnd || b.EndTail != 0.8 || !b.EndText || b.From["pace_step_wps"] != ProjectQAFile {
		t.Fatalf("bounds = %+v", b)
	}
	if b.From["fade_drop_lu"] != "default" || b.FadeDrop != 10 {
		t.Errorf("a bound the project leaves out stays the kit's: %+v", b)
	}
	step := 0.5
	b.Apply(&QABounds{PaceStep: &step}, "storyboard")
	if b.PaceStep != 0.5 || b.From["pace_step_wps"] != "storyboard" {
		t.Errorf("the storyboard's step = %g from %s", b.PaceStep, b.From["pace_step_wps"])
	}
	r := &Report{Checks: nil, Bounds: b}
	if md := r.Markdown(); !strings.Contains(md, "pace_min_wps ("+ProjectQAFile+")") || !strings.Contains(md, "pace_step_wps (storyboard)") {
		t.Errorf("markdown doesn't name where the bounds came from:\n%s", md)
	}
	// An unknown field and a bad value are refused.
	dir := t.TempDir()
	bad := filepath.Join(dir, "qa.json")
	os.WriteFile(bad, []byte(`{"pace_stepp": 1}`), 0o644)
	if _, err := LoadQABounds(bad); err == nil || !strings.Contains(err.Error(), "pace_stepp") {
		t.Errorf("unknown field: %v", err)
	}
	noise, wm := 1.5, Watermark{X: 0.9, Y: 0.9, W: 0.3, H: 0.1}
	if ps := (&QABounds{StillNoise: &noise, AIWatermark: &wm}).Problems("qa.json", Formats[0]); len(ps) != 2 {
		t.Errorf("problems = %v", ps)
	}
}
