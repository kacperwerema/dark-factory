package reel

import (
	"context"
	"fmt"
	"math"
	"strings"
)

// The checks from a project owner's reel rules: an even voice pace, no
// shot twice, an ending that holds and fades, and the AI label on the
// whole reel. Their bounds are in Bounds; a project sets its own in
// reels/qa.json (ProjectQAFile).

// paceMinWords is the fewest words a scene needs for its pace to mean
// anything; a shorter scene is listed, not judged.
const paceMinWords = 3

// ScenePace is a narrated scene's pace: its words over the time from its
// first word's start to its last word's end.
type ScenePace struct {
	Scene string
	Words int
	WPS   float64
}

// Paces are the plan's narrated scenes' paces, in order; a scene under
// paceMinWords words has WPS 0.
func Paces(p *Plan) []ScenePace {
	var out []ScenePace
	for _, s := range p.Scenes {
		if s.Narration == nil || len(s.Narration.Words) == 0 {
			continue
		}
		ws := s.Narration.Words
		sp := ScenePace{Scene: s.ID, Words: len(ws)}
		if span := ws[len(ws)-1].End - ws[0].Start; len(ws) >= paceMinWords && span > 0 {
			sp.WPS = round2(float64(len(ws)) / span)
		}
		out = append(out, sp)
	}
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func judgePace(p *Plan, b Bounds) Check {
	c := Check{Name: CheckPace, Bound: fmt.Sprintf("%g-%g words/s in each narrated scene", b.PaceMin, b.PaceMax)}
	if b.PaceStep > 0 {
		c.Bound += fmt.Sprintf(", neighbours within %g", b.PaceStep)
	}
	paces := Paces(p)
	if len(paces) == 0 {
		c.OK, c.Measured = true, "no narration"
		return c
	}
	var parts []string
	var prev *ScenePace
	for i := range paces {
		sp := &paces[i]
		if sp.WPS == 0 {
			parts = append(parts, fmt.Sprintf("%s – (%d words)", sp.Scene, sp.Words))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %.2f", sp.Scene, sp.WPS))
		if sp.WPS < b.PaceMin-1e-9 || sp.WPS > b.PaceMax+1e-9 {
			c.Details = append(c.Details, fmt.Sprintf("scene %s: %.2f words/s is outside %g-%g: regenerate its narration at the reel's pace (pace_min_wps, pace_max_wps)", sp.Scene, sp.WPS, b.PaceMin, b.PaceMax))
		}
		if prev != nil && b.PaceStep > 0 {
			if d := round2(sp.WPS - prev.WPS); math.Abs(d) > b.PaceStep+1e-9 {
				c.Details = append(c.Details, fmt.Sprintf("scene %s → %s: %.2f → %.2f words/s (%+.2f, step %g): regenerate one of them, or record neighbouring scenes in one take (pace_step_wps)", prev.Scene, sp.Scene, prev.WPS, sp.WPS, d, b.PaceStep))
			}
		}
		prev = sp
	}
	c.OK = len(c.Details) == 0
	c.Measured = strings.Join(parts, ", ") + " words/s"
	return c
}

// Shot is one clip's sampled frame: ThumbSide x ThumbSide grey pixels from
// its own file at At seconds, or the error reading it.
type Shot struct {
	Scene  string
	File   string
	At     float64
	Pixels []byte
	Err    string
}

// ClipSize is an AI clip's frame, or the error reading it.
type ClipSize struct {
	W, H int
	Err  string
}

func isAIClip(c PlanClip) bool { return c.AIGenerated || c.Source == SourceAI }

// clipMiddle is the second in the clip's own file at the middle of what
// the reel shows of it; 0 for an image.
func clipMiddle(p *Plan, c PlanClip) float64 {
	if imageClip.MatchString(c.File) {
		return 0
	}
	fps := float64(p.FPS)
	if fps <= 0 {
		fps = defaultFPS
	}
	rate := c.Rate
	if rate <= 0 {
		rate = 1
	}
	shown := float64(c.Frames) / fps * rate
	if c.End > c.Start && shown > c.End-c.Start {
		shown = c.End - c.Start
	}
	return round3(c.Start + shown/2)
}

// measureClips samples one frame of each clip (unless repeat_difference is
// below 0) and reads each AI clip's size.
func measureClips(ctx context.Context, t Tools, p *Plan, b Bounds) ([]Shot, map[string]ClipSize) {
	var shots []Shot
	sizes := map[string]ClipSize{}
	for _, s := range p.Scenes {
		for _, c := range s.Clips {
			if b.RepeatDifference >= 0 {
				sh := Shot{Scene: s.ID, File: c.File, At: clipMiddle(p, c)}
				px, err := t.Thumbnail(ctx, c.File, sh.At)
				if err != nil {
					sh.Err = firstLine(err.Error())
				}
				sh.Pixels = px
				shots = append(shots, sh)
			}
			if _, done := sizes[c.File]; isAIClip(c) && c.Source != SourceAppRecording && !done {
				pr, err := t.Probe(ctx, c.File)
				switch {
				case err != nil:
					sizes[c.File] = ClipSize{Err: firstLine(err.Error())}
				case !pr.HasVideo:
					sizes[c.File] = ClipSize{W: 0, H: 0, Err: "no video stream (an image: the label check reads its size only from a video)"}
				default:
					w := pr.Width
					if pr.SARNum > 0 && pr.SARDen > 0 {
						w = w * pr.SARNum / pr.SARDen
					}
					sizes[c.File] = ClipSize{W: w, H: pr.Height}
				}
			}
		}
	}
	return shots, sizes
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// sampling says how much of the reel the checks looked at.
func sampling(m Measured, p *Plan) string {
	fps := p.FPS
	if fps <= 0 {
		fps = defaultFPS
	}
	var parts []string
	if m.Probe.HasVideo {
		parts = append(parts, fmt.Sprintf("every frame at %d fps, %d frames (black-frames, frozen-frames)", fps, int(math.Round(m.Probe.Duration*float64(fps)))))
	} else {
		parts = append(parts, "no video stream")
	}
	n := 0
	for _, s := range m.Shots {
		if s.Err == "" {
			n++
		}
	}
	if len(m.Shots) > 0 {
		parts = append(parts, fmt.Sprintf("1 frame per clip from its own file, %d frames (repeated-shot)", n))
	} else {
		parts = append(parts, "no frames compared (repeated-shot compares files only)")
	}
	if m.Probe.HasAudio {
		parts = append(parts, "loudness every 0.1 s (loudness, ending)")
	}
	return strings.Join(parts, "; ")
}

// Difference is the mean absolute difference of two thumbnails, 0 to 1.
func Difference(a, b []byte) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 1
	}
	sum := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		sum += d
	}
	return float64(sum) / float64(len(a)) / 255
}

func judgeRepeated(m Measured, p *Plan, b Bounds) Check {
	c := Check{Name: CheckRepeat, Bound: "each clip's file in one scene only"}
	if b.RepeatDifference >= 0 {
		c.Bound += fmt.Sprintf("; sampled frames of two scenes more than %g apart", b.RepeatDifference)
	}
	first := map[string]string{}
	clips := 0
	for _, s := range p.Scenes {
		seen := map[string]bool{}
		for _, cl := range s.Clips {
			clips++
			if seen[cl.File] {
				continue
			}
			seen[cl.File] = true
			if at, ok := first[cl.File]; ok {
				c.Details = append(c.Details, fmt.Sprintf("scene %s plays %s again, already in scene %s: every shot once", s.ID, filepathBase(cl.File), at))
				continue
			}
			first[cl.File] = s.ID
		}
	}
	for i, a := range m.Shots {
		if a.Err != "" {
			c.Warnings = append(c.Warnings, fmt.Sprintf("scene %s: no frame of %s to compare: %s", a.Scene, filepathBase(a.File), a.Err))
			continue
		}
		for _, o := range m.Shots[i+1:] {
			if o.Err != "" || o.Scene == a.Scene || o.File == a.File {
				continue
			}
			if d := Difference(a.Pixels, o.Pixels); d <= b.RepeatDifference {
				c.Details = append(c.Details, fmt.Sprintf("scene %s (%s at %.2f s) and scene %s (%s at %.2f s) show near-identical frames (difference %.3f, bound %g): one shot twice; a new shot, or raise repeat_difference", a.Scene, filepathBase(a.File), a.At, o.Scene, filepathBase(o.File), o.At, d, b.RepeatDifference))
			}
		}
	}
	c.OK = len(c.Details) == 0
	switch {
	case clips == 0:
		c.Measured = "no clips"
	case c.OK:
		c.Measured = fmt.Sprintf("none in %d clips", clips)
	default:
		c.Measured = fmt.Sprintf("%d repeat(s) in %d clips", len(c.Details), clips)
	}
	return c
}

// endText is the last scene's own on-screen text, as the template draws it:
// the cta card's text, a stamp, or the scene's title (left out over a phone).
func endText(drawn, fresh *Plan, s PlanScene) string {
	for _, d := range drawn.Scenes {
		if d.ID == s.ID && len(d.Stamps) > 0 {
			return fmt.Sprintf("stamp %q", d.Stamps[0].Text)
		}
	}
	switch {
	case s.Role == "cta" && fresh.CTA.Text != "":
		return fmt.Sprintf("the end card's %q", clip(fresh.CTA.Text, 40))
	case s.Role != "cta" && s.Text != "" && !hasAppClip(s):
		return fmt.Sprintf("title %q", clip(s.Text, 40))
	}
	return ""
}

func hasAppClip(s PlanScene) bool {
	for _, c := range s.Clips {
		if c.Source == SourceAppRecording {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func overlaps(a, b Box) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func judgeEnding(m Measured, drawn, fresh *Plan, b Bounds) Check {
	c := Check{Name: CheckEnding, Bound: fmt.Sprintf("%g s or more after the last word", b.EndTail)}
	if b.EndText {
		c.Bound += "; the last scene's own text, clear of the captions"
	}
	if b.FadeDrop > 0 {
		c.Bound += fmt.Sprintf("; music falls %g LU or more at the end", b.FadeDrop)
	}
	if len(fresh.Scenes) == 0 {
		c.Measured = "no scenes"
		return c
	}
	last := fresh.Scenes[len(fresh.Scenes)-1]
	// The tail is the storyboard's (a file cut short is duration's fail);
	// the fade is the file's own.
	end, fileEnd := fresh.Duration, fresh.Duration
	if m.Probe.Duration > 0 {
		fileEnd = m.Probe.Duration
	}
	var measured []string
	// The tail after the last word.
	lastWord, words := 0.0, false
	for _, s := range fresh.Scenes {
		if s.Narration != nil && len(s.Narration.Words) > 0 {
			lastWord, words = math.Max(lastWord, s.Narration.Words[len(s.Narration.Words)-1].End), true
		}
	}
	if words {
		tail := end - lastWord
		measured = append(measured, fmt.Sprintf("last word %.2f s before the end", tail))
		if tail < b.EndTail-0.001 {
			c.Details = append(c.Details, fmt.Sprintf("the last word ends at %.2f s, %.2f s before the reel ends at %.2f s: lengthen scene %s's duration by %.2f s (end_tail_seconds)", lastWord, tail, end, last.ID, b.EndTail-tail))
		}
	} else {
		measured = append(measured, "no narration")
	}
	// The last scene's own text.
	if b.EndText {
		t := endText(drawn, fresh, last)
		if t == "" {
			c.Details = append(c.Details, fmt.Sprintf("scene %s, the last, shows no text of its own, only captions: put the punchline on screen in large type (its text, a stamp, or the cta card)", last.ID))
			measured = append(measured, "no end text")
		} else {
			measured = append(measured, "end text: "+t)
		}
		for _, d := range drawn.Scenes {
			if d.ID != last.ID {
				continue
			}
			for _, st := range d.Stamps {
				for _, q := range drawn.Cues {
					if q.Scene == d.ID && overlaps(st.Box, q.Box) {
						c.Details = append(c.Details, fmt.Sprintf("stamp %q in scene %s sits on the caption %q: move the captions (captions.position) or the stamp", st.Text, d.ID, q.Text))
					}
				}
			}
		}
	}
	// The music's fade.
	switch {
	case fresh.Music == nil || b.FadeDrop <= 0:
		if fresh.Music == nil {
			measured = append(measured, "no music")
		}
	case len(m.Momentary) == 0:
		c.Details = append(c.Details, "no loudness readings to judge the music's ending from")
	default:
		peak, endM := math.Inf(-1), m.Momentary[len(m.Momentary)-1].M
		for _, l := range m.Momentary {
			if l.T >= fileEnd-1.5 && l.T <= fileEnd-0.4 {
				peak = math.Max(peak, l.M)
			}
		}
		drop := peak - endM
		if math.IsInf(peak, -1) {
			drop = 0
		}
		if math.IsInf(endM, -1) || endM < -70 {
			measured = append(measured, "the sound ends in silence")
		} else {
			measured = append(measured, fmt.Sprintf("the sound falls %.1f LU at the end", drop))
			if drop < b.FadeDrop {
				c.Details = append(c.Details, fmt.Sprintf("the reel ends at %.1f LUFS momentary, %.1f LU under the %.1f of its last 1.5 s: the music is cut, not faded out (render fades it over the last 1 s; a file mixed elsewhere wants afade=t=out)", endM, drop, peak))
			}
		}
	}
	c.OK = len(c.Details) == 0
	c.Measured = strings.Join(measured, "; ")
	return c
}

func judgeAILabel(m Measured, drawn, fresh *Plan, b Bounds) Check {
	c := Check{Name: CheckAILabel, Bound: "a label over the whole reel, inside the frame, when it has AI clips"}
	if b.AILabel {
		c.Bound = "a label over the whole reel, inside the frame"
	}
	var ai []string
	type shown struct {
		scene string
		file  string
	}
	var shownAI []shown
	named := map[string]bool{}
	for _, s := range fresh.Scenes {
		for _, cl := range s.Clips {
			if !isAIClip(cl) {
				continue
			}
			if !named[cl.File] {
				ai = append(ai, filepathBase(cl.File))
			}
			if sh := (shown{s.ID, cl.File}); cl.Source != SourceAppRecording && !named[s.ID+"\x00"+cl.File] {
				shownAI = append(shownAI, sh)
				named[s.ID+"\x00"+cl.File] = true
			}
			named[cl.File] = true
		}
	}
	f := drawn.Frame()
	fw, fh := float64(f.Width), float64(f.Height)
	switch l := drawn.Label; {
	case len(ai) == 0 && !b.AILabel:
		c.OK, c.Measured = true, "no AI clips"
		return c
	case l == nil:
		c.Measured = "no label"
		why := "the project asks every reel for one (ai_label)"
		if len(ai) > 0 {
			why = fmt.Sprintf("%d AI clip(s) (%s) carry their own badge only while they play", len(ai), strings.Join(ai, ", "))
		}
		c.Details = append(c.Details, fmt.Sprintf("no label over the reel: %s; give the storyboard a label (e.g. \"AI voice and video\")", why))
	default:
		x := l.Box
		if x.X < 0 || x.Y < 0 || x.X+x.W > fw+0.5 || x.Y+x.H > fh+0.5 || x.W <= 0 || x.H <= 0 {
			c.Details = append(c.Details, fmt.Sprintf("label %q, box %gx%g at %g,%g, runs off the %s frame (format %s): a shorter label", l.Text, x.W, x.H, x.X, x.Y, f.Size(), f.Name))
		}
		c.Measured = fmt.Sprintf("label %q over the whole reel in %s", l.Text, f.Size())
	}
	c.OK = len(c.Details) == 0
	// The watermark: what the format's cover crop cuts off an AI clip.
	w := b.AIWatermark
	for _, s := range shownAI {
		sz, ok := m.ClipSizes[s.file]
		if !ok {
			continue
		}
		if sz.Err != "" || sz.W <= 0 || sz.H <= 0 {
			c.Warnings = append(c.Warnings, fmt.Sprintf("scene %s: no size for %s, so its watermark's crop is unchecked: %s", s.scene, filepathBase(s.file), sz.Err))
			continue
		}
		cw, ch := float64(sz.W), float64(sz.H)
		scale := math.Max(fw/cw, fh/ch)
		cx := (1 - fw/(cw*scale)) / 2 // the share cut off each side
		cy := (1 - fh/(ch*scale)) / 2 // and off the top and the bottom
		const eps = 0.001
		if w.X < cx-eps || w.X+w.W > 1-cx+eps || w.Y < cy-eps || w.Y+w.H > 1-cy+eps {
			c.Warnings = append(c.Warnings, fmt.Sprintf("scene %s: %s (%dx%d) is cropped to the %s frame (format %s), %.0f%% off each side and %.0f%% off the top and the bottom, into its watermark (ai_watermark x %.2f-%.2f, y %.2f-%.2f): the AI tool's mark may not show (the label still discloses it): a clip made in this shape keeps it", s.scene, filepathBase(s.file), sz.W, sz.H, f.Size(), f.Name, cx*100, cy*100, w.X, w.X+w.W, w.Y, w.Y+w.H))
		}
	}
	return c
}
