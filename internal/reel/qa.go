package reel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"time"
)

// The QA checks, in report order.
const (
	CheckDuration = "duration"
	CheckAspect   = "aspect"
	CheckLoudness = "loudness"
	CheckVoice    = "voice"
	CheckBlack    = "black-frames"
	CheckFrozen   = "frozen-frames"
	CheckSafeZone = "safe-zone"
	CheckSync     = "caption-sync"
	CheckInScene  = "caption-scene"
	CheckPace     = "voice-pace"
	CheckRepeat   = "repeated-shot"
	CheckEnding   = "ending"
	CheckAILabel  = "ai-label"
)

// CheckNames are the checks in order.
var CheckNames = []string{CheckDuration, CheckAspect, CheckLoudness, CheckVoice, CheckBlack, CheckFrozen, CheckSafeZone, CheckSync, CheckInScene, CheckPace, CheckRepeat, CheckEnding, CheckAILabel}

// Check is one QA check's verdict.
type Check struct {
	Name     string   `json:"name"`
	OK       bool     `json:"ok"`
	Measured string   `json:"measured"`
	Bound    string   `json:"bound"`
	Details  []string `json:"details,omitempty"`
	// Warnings are worth a look but don't fail the check.
	Warnings []string `json:"warnings,omitempty"`
}

// Report is a reel's QA.
type Report struct {
	File       string    `json:"file"`
	Storyboard string    `json:"storyboard"`
	Plan       string    `json:"plan"`
	Date       time.Time `json:"date"`
	Pass       bool      `json:"pass"`
	// Sampling says how much of the reel each check looked at.
	Sampling string  `json:"sampling"`
	Checks   []Check `json:"checks"`
	Bounds   Bounds  `json:"bounds"`
}

// Failed is the checks that failed.
func (r *Report) Failed() []Check {
	var out []Check
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c)
		}
	}
	return out
}

// Summary is the report in a few lines: the verdict, then one per check.
func (r *Report) Summary() string {
	var b strings.Builder
	if r.Pass {
		fmt.Fprintf(&b, "QA: pass (%d checks)\n", len(r.Checks))
	} else {
		fmt.Fprintf(&b, "QA: FAIL (%d of %d checks)\n", len(r.Failed()), len(r.Checks))
	}
	if r.Sampling != "" {
		fmt.Fprintf(&b, "Sampling: %s\n", r.Sampling)
	}
	for _, c := range r.Checks {
		mark := "✓"
		if !c.OK {
			mark = "✗"
		}
		fmt.Fprintf(&b, "%s %s: %s (bound: %s)\n", mark, c.Name, c.Measured, c.Bound)
		if !c.OK {
			for _, d := range c.Details {
				fmt.Fprintf(&b, "    %s\n", d)
			}
		}
		for _, w := range c.Warnings {
			fmt.Fprintf(&b, "    ⚠ %s\n", w)
		}
	}
	return b.String()
}

// Markdown is the report as the shelf shows it beside the video.
func (r *Report) Markdown() string {
	var b strings.Builder
	verdict := "pass"
	if !r.Pass {
		verdict = "FAIL"
	}
	fmt.Fprintf(&b, "## Reel QA: %s\n\n", verdict)
	fmt.Fprintf(&b, "%s, %s\n\n", filepathBase(r.File), r.Date.Local().Format("2006-01-02 15:04"))
	if r.Sampling != "" {
		fmt.Fprintf(&b, "Sampling: %s\n\n", r.Sampling)
	}
	b.WriteString("| Check | Result | Measured | Bound |\n|---|---|---|---|\n")
	for _, c := range r.Checks {
		res := "pass"
		if !c.OK {
			res = "**fail**"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", c.Name, res, c.Measured, c.Bound)
	}
	for _, c := range r.Checks {
		if len(c.Details) == 0 && len(c.Warnings) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n**%s**\n\n", c.Name)
		for _, d := range c.Details {
			fmt.Fprintf(&b, "- %s\n", d)
		}
		for _, w := range c.Warnings {
			fmt.Fprintf(&b, "- ⚠ %s\n", w)
		}
	}
	b.WriteString("\nBounds not from the kit's defaults:")
	any := false
	for _, k := range boundKeys {
		if src := r.Bounds.From[k]; src != "default" {
			fmt.Fprintf(&b, " %s (%s)", k, src)
			any = true
		}
	}
	if !any {
		b.WriteString(" none")
	}
	b.WriteString(".\n")
	return b.String()
}

func filepathBase(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// QAInput is what QA reads: the MP4, the plan render wrote (its captions
// are what the template drew), the plan worked out from the storyboard
// now (the words as the TTS timed them), the narration stem and bounds.
type QAInput struct {
	File       string
	Storyboard string
	PlanFile   string
	Drawn      *Plan
	Fresh      *Plan
	// Narration is the narration stem; "" reads the reel's own audio
	// (music in the mix then counts as sound).
	Narration string
	Bounds    Bounds
}

// LoadPlan reads a plan render wrote.
func LoadPlan(path string) (*Plan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &p, nil
}

// RunQA checks the reel with ffprobe and ffmpeg.
func RunQA(ctx context.Context, t Tools, in QAInput, now time.Time) (*Report, error) {
	if in.Drawn == nil {
		in.Drawn = in.Fresh
	}
	if in.Fresh == nil {
		return nil, errors.New("QA needs the storyboard's plan")
	}
	probe, err := t.Probe(ctx, in.File)
	if err != nil {
		return nil, err
	}
	var loud float64
	var loudErr error
	var momentary []Loud
	if probe.HasAudio {
		out, err := t.ffmpeg(ctx, "-i", in.File, "-vn", "-af", "ebur128=framelog=info", "-f", "null", "-")
		if err != nil {
			return nil, err
		}
		loud, loudErr = ParseLoudness(out)
		momentary = ParseMomentary(out)
	} else {
		loudErr = errors.New("the reel has no audio stream")
	}
	var black, frozen []Span
	if probe.HasVideo {
		out, err := t.ffmpeg(ctx, "-i", in.File, "-an", "-vf", pictureFilter(in.Drawn, in.Bounds), "-f", "null", "-")
		if err != nil {
			return nil, err
		}
		black, frozen = ParseBlack(out), ParseFrozen(out, probe.Duration)
	}
	src := in.Narration
	if src == "" {
		src = in.File
	}
	var speech []Span
	speechErr := error(nil)
	if probe.HasAudio || in.Narration != "" {
		out, err := t.ffmpeg(ctx, "-i", src, "-vn", "-af", "silencedetect=noise=-40dB:d=0.1", "-f", "null", "-")
		if err != nil {
			speechErr = err
		} else {
			speech = ParseSpeech(out, probe.Duration)
		}
	}
	m := Measured{Probe: probe, Loudness: loud, LoudnessErr: loudErr, Momentary: momentary, Black: black, Frozen: frozen, Speech: speech, SpeechErr: speechErr, SpeechOnMix: in.Narration == ""}
	m.Shots, m.ClipSizes = measureClips(ctx, t, in.Fresh, in.Bounds)
	r := &Report{File: in.File, Storyboard: in.Storyboard, Plan: in.PlanFile, Date: now, Bounds: in.Bounds}
	r.Sampling = sampling(m, in.Fresh)
	r.Checks = Judge(m, in.Drawn, in.Fresh, in.Bounds)
	r.Pass = len(r.Failed()) == 0
	return r, nil
}

// Measured is what the tools measured on a reel.
type Measured struct {
	Probe       Probe
	Loudness    float64
	LoudnessErr error
	Black       []Span
	Frozen      []Span
	Speech      []Span
	SpeechErr   error
	// SpeechOnMix: Speech was measured on the reel's own audio, not a
	// narration stem, so music under the voice counts as speech.
	SpeechOnMix bool
	// Momentary is ebur128's momentary loudness every 0.1 s.
	Momentary []Loud
	// Shots is one sampled frame per clip; ClipSizes each AI clip's size
	// (width, height) by its file, or the error reading it.
	Shots     []Shot
	ClipSizes map[string]ClipSize
}

// Judge holds the measurements to the bounds: drawn is the plan the
// template rendered, fresh the plan from the storyboard now.
func Judge(m Measured, drawn, fresh *Plan, b Bounds) []Check {
	return []Check{
		judgeDuration(m, fresh, b),
		judgeAspect(m, fresh.Frame()),
		judgeLoudness(m, b),
		judgeVoice(m, fresh, b),
		judgeBlack(m, b),
		judgeFrozen(m, fresh, b),
		judgeSafeZone(drawn, b),
		judgeSync(m, drawn, fresh, b),
		judgeInScene(drawn),
		judgePace(fresh, b),
		judgeRepeated(m, fresh, b),
		judgeEnding(m, drawn, fresh, b),
		judgeAILabel(m, drawn, fresh, b),
	}
}

func judgeDuration(m Measured, p *Plan, b Bounds) Check {
	d := m.Probe.Duration
	c := Check{Name: CheckDuration, Measured: fmt.Sprintf("%.2f s (plan %.2f s)", d, p.Duration),
		Bound: fmt.Sprintf("%g-%g s, within %g s of the plan", b.MinSeconds, b.MaxSeconds, b.PlanSlack)}
	c.OK = d >= b.MinSeconds && d <= b.MaxSeconds && math.Abs(d-p.Duration) <= b.PlanSlack
	if d < b.MinSeconds || d > b.MaxSeconds {
		c.Details = append(c.Details, fmt.Sprintf("%.2f s is outside %g-%g s", d, b.MinSeconds, b.MaxSeconds))
	}
	if diff := d - p.Duration; math.Abs(diff) > b.PlanSlack {
		c.Details = append(c.Details, fmt.Sprintf("%+.2f s off the storyboard's plan: re-render, or fix the scene durations", diff))
	}
	return c
}

// judgeAspect holds the file to the storyboard's format f.
func judgeAspect(m Measured, f Format) Check {
	p := m.Probe
	c := Check{Name: CheckAspect, Bound: fmt.Sprintf("%s (%.4f)", f.Name, f.Aspect())}
	if !p.HasVideo {
		c.Measured = "no video stream"
		return c
	}
	a := p.Aspect()
	c.Measured = fmt.Sprintf("%dx%d, SAR %d:%d, %.4f", p.Width, p.Height, p.SARNum, p.SARDen, a)
	c.OK = math.Abs(a-f.Aspect()) < 0.005
	if !c.OK {
		c.Details = append(c.Details, fmt.Sprintf("the storyboard's format is %s (%s): the template's composition or the encode is another shape; another shape wants format: %s in the storyboard", f.Name, f.Size(), strings.Join(FormatNames(), ", ")))
	} else if p.Width < f.Width {
		c.Details = append(c.Details, fmt.Sprintf("%dx%d is below %s: the platforms upscale it", p.Width, p.Height, f.Size()))
	}
	return c
}

func judgeLoudness(m Measured, b Bounds) Check {
	c := Check{Name: CheckLoudness, Bound: fmt.Sprintf("%g LUFS ±%g", b.LUFS, b.LUFSSlack)}
	if m.LoudnessErr != nil {
		c.Measured = m.LoudnessErr.Error()
		return c
	}
	if math.IsInf(m.Loudness, -1) {
		c.Measured = "silent (-inf LUFS)"
		c.Details = append(c.Details, "no sound: give the storyboard narration or music")
		return c
	}
	c.Measured = fmt.Sprintf("%.1f LUFS integrated", m.Loudness)
	c.OK = math.Abs(m.Loudness-b.LUFS) <= b.LUFSSlack
	if !c.OK {
		c.Details = append(c.Details, fmt.Sprintf("%+.1f LU off %g: render encodes to %g LUFS; a file encoded elsewhere needs loudnorm", m.Loudness-b.LUFS, b.LUFS, b.LUFS))
	}
	return c
}

// judgeVoice holds a reel to narration_required: a narrated scene in the
// storyboard and speech in the audio (silencedetect on the narration stem,
// else the reel's mix).
func judgeVoice(m Measured, p *Plan, b Bounds) Check {
	c := Check{Name: CheckVoice, Bound: "narration not required"}
	if !b.NarrationRequired {
		c.OK, c.Measured = true, "not judged"
		return c
	}
	c.Bound = "narration required: a narrated scene and speech in the audio"
	narrated := 0
	for _, s := range p.Scenes {
		if s.Narration != nil {
			narrated++
		}
	}
	var said float64
	for _, s := range m.Speech {
		said += s.End - s.Start
	}
	switch {
	case m.SpeechErr != nil:
		c.Measured = "speech not measured: " + m.SpeechErr.Error()
	default:
		c.Measured = fmt.Sprintf("%d narrated scene(s), %.2f s of speech", narrated, said)
	}
	if narrated == 0 {
		c.Details = append(c.Details, "no scene has narration: give the storyboard a voice (narration: on its scenes)")
	}
	if m.SpeechErr == nil && said == 0 {
		c.Details = append(c.Details, "no speech in the audio (silencedetect at -40 dB): the narration is silent or missing from the mix")
	}
	if !m.Probe.HasAudio {
		c.Details = append(c.Details, "the reel has no audio stream")
	}
	c.OK = m.SpeechErr == nil && len(c.Details) == 0
	return c
}

func judgeBlack(m Measured, b Bounds) Check {
	c := Check{Name: CheckBlack, Bound: fmt.Sprintf("no black stretch of %g s or more", b.BlackSeconds)}
	var long []Span
	for _, s := range m.Black {
		if s.End-s.Start >= b.BlackSeconds-0.001 {
			long = append(long, s)
		}
	}
	c.OK = len(long) == 0 && m.Probe.HasVideo
	switch {
	case !m.Probe.HasVideo:
		c.Measured = "no video stream"
	case len(long) == 0:
		c.Measured = "none"
	default:
		c.Measured = fmt.Sprintf("%d black stretch(es)", len(long))
		for _, s := range long {
			c.Details = append(c.Details, fmt.Sprintf("black %.2f-%.2f s (%.2f s): a clip missing, shorter than its scene, or a fade too long", s.Start, s.End, s.End-s.Start))
		}
	}
	return c
}

// freezeNoise is the default still_noise: how much two frames may differ
// (mean over the picture, 0 to 1) and still count as the same; ffmpeg's
// own default, -60 dB.
const freezeNoise = 0.001

// pictureFilter is the one pass over the picture: blackdetect on the frames
// as they are, then freezedetect with the captions masked. A caption that
// changes over a still shot is motion to freezedetect and hides the still.
func pictureFilter(drawn *Plan, b Bounds) string {
	return fmt.Sprintf("blackdetect=d=%g:pix_th=0.10,%sfreezedetect=n=%g:d=%g", b.BlackSeconds, captionMask(drawn), b.StillNoise, b.StillSeconds)
}

// captionMask is a drawbox over the plan's caption boxes, as fractions of
// the frame, with a trailing comma. It is empty without captions, and when
// they take over half the frame: masked, every picture would look still.
func captionMask(p *Plan) string {
	if len(p.Cues) == 0 {
		return ""
	}
	f := p.Frame()
	w, h := float64(f.Width), float64(f.Height)
	x0, y0, x1, y1 := w, h, 0.0, 0.0
	for _, q := range p.Cues {
		x0, y0 = math.Min(x0, q.Box.X), math.Min(y0, q.Box.Y)
		x1, y1 = math.Max(x1, q.Box.X+q.Box.W), math.Max(y1, q.Box.Y+q.Box.H)
	}
	x0, y0, x1, y1 = math.Max(0, x0), math.Max(0, y0), math.Min(w, x1), math.Min(h, y1)
	if x1 <= x0 || y1 <= y0 || (x1-x0)*(y1-y0) > w*h/2 {
		return ""
	}
	return fmt.Sprintf("drawbox=x=iw*%.4f:y=ih*%.4f:w=iw*%.4f:h=ih*%.4f:color=black:t=fill,", x0/w, y0/h, (x1-x0)/w, (y1-y0)/h)
}

// imageClip is what the template draws as a still (its Media.tsx isImage).
var imageClip = regexp.MustCompile(`(?i)\.(png|jpe?g|webp|gif|svg)$`)

// askedStills are the stretches the storyboard asks to stand still: the cta
// scene (the end card, whatever its clips), a scene with no clips (a title
// card on the brand background) and an image clip's share of its scene.
// With still_end off nothing in the last scene is asked: it must move to
// the end.
func askedStills(p *Plan, b Bounds) []Span {
	var out []Span
	for i, s := range p.Scenes {
		if !b.StillEnd && i == len(p.Scenes)-1 {
			continue
		}
		if s.Role == "cta" || len(s.Clips) == 0 {
			out = append(out, Span{s.Start, round3(s.Start + s.Duration)})
			continue
		}
		for _, c := range s.Clips {
			if imageClip.MatchString(c.File) {
				out = append(out, clipSpan(p, s, c))
			}
		}
	}
	return out
}

// clipSpan is a clip's share of its scene on the reel's clock.
func clipSpan(p *Plan, s PlanScene, c PlanClip) Span {
	fps := float64(p.FPS)
	if fps <= 0 {
		fps = defaultFPS
	}
	start := s.Start + float64(c.From)/fps
	return Span{round3(start), round3(start + float64(c.Frames)/fps)}
}

// cutOut is what is left of s without the spans in without, which are in order.
func cutOut(s Span, without []Span) []Span {
	var out []Span
	at := s.Start
	for _, w := range without {
		if w.End <= at || w.Start >= s.End {
			continue
		}
		if w.Start > at {
			out = append(out, Span{at, w.Start})
		}
		at = w.End
	}
	if at < s.End {
		out = append(out, Span{at, s.End})
	}
	return out
}

// shownAt says what the plan shows at t: the scene and its clip.
func shownAt(p *Plan, t float64) string {
	for _, s := range p.Scenes {
		if t < s.Start || t >= s.Start+s.Duration {
			continue
		}
		for _, c := range s.Clips {
			if sp := clipSpan(p, s, c); t >= sp.Start && t < sp.End {
				return fmt.Sprintf(" in scene %s (%s)", s.ID, filepathBase(c.File))
			}
		}
		return " in scene " + s.ID
	}
	return ""
}

func judgeFrozen(m Measured, p *Plan, b Bounds) Check {
	c := Check{Name: CheckFrozen, Bound: fmt.Sprintf("no still stretch of %g s or more (noise %g) the storyboard doesn't ask for", b.StillSeconds, b.StillNoise)}
	if !m.Probe.HasVideo {
		c.Measured = "no video stream"
		return c
	}
	asked := askedStills(p, b)
	n, left := 0, 0
	for _, s := range m.Frozen {
		found := false
		for _, r := range cutOut(s, asked) {
			if r.End-r.Start < b.StillSeconds-0.001 {
				continue
			}
			found = true
			n++
			c.Details = append(c.Details, fmt.Sprintf("frozen %.2f-%.2f s (%.2f s)%s: the clip is shorter than its share and holds its last frame, or nothing in it moves: a longer or livelier clip, or a shorter scene; a still on purpose is an image clip (or raise qa: still_seconds)", r.Start, r.End, r.End-r.Start, shownAt(p, (r.Start+r.End)/2)))
		}
		if !found {
			left++
		}
	}
	c.OK = n == 0
	switch {
	case n > 0:
		c.Measured = fmt.Sprintf("%d still stretch(es)", n)
	case left > 0:
		c.Measured = fmt.Sprintf("none (%d the storyboard asks for)", left)
	default:
		c.Measured = "none"
	}
	return c
}

func judgeSafeZone(p *Plan, b Bounds) Check {
	z := b.SafeZone
	f := p.Frame()
	fw, fh := float64(f.Width), float64(f.Height)
	c := Check{Name: CheckSafeZone, Bound: fmt.Sprintf("inside top %g, bottom %g, left %g, right %g px of %s", z.Top, z.Bottom, z.Left, z.Right, f.Size())}
	narrated := false
	for _, s := range p.Scenes {
		if s.Narration != nil {
			narrated = true
		}
	}
	if len(p.Cues) == 0 && narrated {
		c.Measured = "no caption cues in the plan"
		c.Details = append(c.Details, "the reel has narration but its plan has no captions: re-render with issue-cli reel render")
		return c
	}
	// The parts drawn over the footage: the label and every stamp.
	type part struct {
		what string
		box  Box
	}
	var parts []part
	if p.Label != nil {
		parts = append(parts, part{fmt.Sprintf("label %q", p.Label.Text), p.Label.Box})
	}
	stamps := 0
	for _, s := range p.Scenes {
		for _, st := range s.Stamps {
			stamps++
			parts = append(parts, part{fmt.Sprintf("stamp %q in scene %s at %.2f s", st.Text, s.ID, st.Start), st.Box})
		}
	}
	if len(p.Cues) == 0 && len(parts) == 0 {
		c.OK, c.Measured = true, "no captions (no narration)"
		return c
	}
	out := 0
	for _, q := range p.Cues {
		x := q.Box
		if where := outside(x, z, fw, fh); len(where) > 0 {
			out++
			c.Details = append(c.Details, fmt.Sprintf("%q at %.2f s, box %gx%g at %g,%g: %s", q.Text, q.Start, x.W, x.H, x.X, x.Y, strings.Join(where, ", ")))
		}
	}
	for _, pt := range parts {
		x := pt.box
		if where := outside(x, z, fw, fh); len(where) > 0 {
			out++
			c.Details = append(c.Details, fmt.Sprintf("%s, box %gx%g at %g,%g: %s", pt.what, x.W, x.H, x.X, x.Y, strings.Join(where, ", ")))
		}
	}
	c.OK = out == 0
	if len(parts) == 0 {
		c.Measured = fmt.Sprintf("%d of %d caption boxes outside the safe zone", out, len(p.Cues))
		return c
	}
	var of []string
	of = append(of, fmt.Sprintf("%d caption", len(p.Cues)))
	if p.Label != nil {
		of = append(of, "1 label")
	}
	if stamps > 0 {
		of = append(of, fmt.Sprintf("%d stamp", stamps))
	}
	c.Measured = fmt.Sprintf("%d of %d boxes (%s) outside the safe zone", out, len(p.Cues)+len(parts), strings.Join(of, ", "))
	return c
}

func judgeSync(m Measured, drawn, fresh *Plan, b Bounds) Check {
	c := Check{Name: CheckSync, Bound: fmt.Sprintf("cues within %g s of their words; speech within %g s of the first word; audio and video start together", b.CueSlack, b.SpeechSlack)}
	words := map[string][]Word{}
	firstWord := map[string]float64{}
	for _, s := range fresh.Scenes {
		if s.Narration != nil {
			words[s.ID] = s.Narration.Words
			if len(s.Narration.Words) > 0 {
				firstWord[s.ID] = s.Narration.Words[0].Start
			}
		}
	}
	worstCue := 0.0
	for _, q := range drawn.Cues {
		if q.Timed {
			continue // timed by seconds, not words: caption-scene checks it
		}
		ws := words[q.Scene]
		if q.From < 0 || q.To >= len(ws) || q.From > q.To {
			c.Details = append(c.Details, fmt.Sprintf("cue %q names words %d-%d, but scene %s now has %d words: re-render after a new narration", q.Text, q.From, q.To, q.Scene, len(ws)))
			worstCue = math.Inf(1)
			continue
		}
		ds, de := q.Start-ws[q.From].Start, q.End-ws[q.To].End
		off := math.Max(math.Abs(ds), math.Abs(de))
		worstCue = math.Max(worstCue, off)
		if off > b.CueSlack {
			c.Details = append(c.Details, fmt.Sprintf("cue %q shows %.2f-%.2f s, its words are %.2f-%.2f s (%+.2f s)", q.Text, q.Start, q.End, ws[q.From].Start, ws[q.To].End, pick(ds, de)))
		}
	}
	worstSpeech := 0.0
	scenes := 0
	switch {
	case m.SpeechErr != nil:
		c.Details = append(c.Details, "speech detection failed: "+m.SpeechErr.Error())
		worstSpeech = math.Inf(1)
	default:
		for _, s := range fresh.Scenes {
			fw, ok := firstWord[s.ID]
			if !ok {
				continue
			}
			scenes++
			on := Onset(m.Speech, s.Start, b.SpeechSlack+0.05)
			if on < 0 {
				c.Details = append(c.Details, fmt.Sprintf("scene %s: no speech after %.2f s, the first word is at %.2f s", s.ID, s.Start, fw))
				worstSpeech = math.Inf(1)
				continue
			}
			off := on - fw
			worstSpeech = math.Max(worstSpeech, math.Abs(off))
			if math.Abs(off) > b.SpeechSlack {
				c.Details = append(c.Details, fmt.Sprintf("scene %s: speech starts at %.2f s, the first word at %.2f s (%+.2f s): the audio is offset or the timings belong to another take", s.ID, on, fw, off))
			}
		}
	}
	if m.SpeechOnMix && m.SpeechErr == nil && worstSpeech > b.SpeechSlack {
		c.Details = append(c.Details, "speech was measured on the reel's mix, not a narration stem (no <name>.narration.wav beside the MP4), so music under the voice reads as speech: keep reel render's stem beside the MP4 or pass --narration <stem>")
	}
	av := 0.0
	if m.Probe.HasAudio && m.Probe.HasVideo {
		av = m.Probe.AudioStart - m.Probe.VideoStart
		if math.Abs(av) > b.CueSlack {
			c.Details = append(c.Details, fmt.Sprintf("audio starts %+.2f s from the video in the file: the encode is offset", av))
		}
	}
	if len(fresh.Cues) == 0 && scenes == 0 {
		c.OK, c.Measured = true, "no narration"
		return c
	}
	c.OK = len(c.Details) == 0
	c.Measured = fmt.Sprintf("cues off by %s s at most, speech by %s s, audio/video %+.2f s", fmtWorst(worstCue), fmtWorst(worstSpeech), av)
	return c
}

// judgeInScene fails a cue that starts before its scene or runs past it:
// a caption line timed past the scene's end, or a plan whose scenes moved.
func judgeInScene(p *Plan) Check {
	c := Check{Name: CheckInScene, Bound: "every caption inside its scene"}
	scenes := map[string]PlanScene{}
	for _, s := range p.Scenes {
		scenes[s.ID] = s
	}
	if len(p.Cues) == 0 {
		c.OK, c.Measured = true, "no captions"
		return c
	}
	out := 0
	for _, q := range p.Cues {
		s, ok := scenes[q.Scene]
		end := round3(s.Start + s.Duration)
		switch {
		case !ok:
			c.Details = append(c.Details, fmt.Sprintf("cue %q names scene %s, which the plan doesn't have: re-render", q.Text, q.Scene))
		case q.Start < s.Start-0.001 || q.End > end+0.001:
			c.Details = append(c.Details, fmt.Sprintf("cue %q shows %.2f-%.2f s, its scene %s runs %.2f-%.2f s: shorten the line's end or lengthen the scene", q.Text, q.Start, q.End, s.ID, s.Start, end))
		default:
			continue
		}
		out++
	}
	c.OK = out == 0
	c.Measured = fmt.Sprintf("%d of %d captions outside their scene", out, len(p.Cues))
	return c
}

func pick(a, b float64) float64 {
	if math.Abs(a) >= math.Abs(b) {
		return a
	}
	return b
}

func fmtWorst(v float64) string {
	if math.IsInf(v, 1) {
		return "?"
	}
	return fmt.Sprintf("%.2f", v)
}
