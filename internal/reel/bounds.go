package reel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// The default frame, 9:16: a plan with no format is in it.
const (
	FrameWidth  = 1080
	FrameHeight = 1920
)

// Format is a frame shape a storyboard asks for: its size, the margins
// the platforms' UI covers on it by default, and where the kit puts the
// upper and lower caption boxes.
type Format struct {
	Name     string   `json:"name"`
	Width    int      `json:"width"`
	Height   int      `json:"height"`
	SafeZone SafeZone `json:"safe_zone"`
	// UpperY is the top of an upper caption box; LowerB how far above the
	// frame's bottom a lower one ends.
	UpperY float64 `json:"-"`
	LowerB float64 `json:"-"`
	// PhoneTop and PhoneScreenW place the phone frame (parts.go): its top
	// and its screen's width.
	PhoneTop     float64 `json:"-"`
	PhoneScreenW float64 `json:"-"`
	// For says where the format goes, for help texts.
	For string `json:"for"`
}

// The formats a storyboard's format: names.
const (
	Format916 = "9:16"
	Format45  = "4:5"
	Format11  = "1:1"
)

// DefaultFormat is the format of a storyboard that names none.
const DefaultFormat = Format916

// Formats are the formats in order. 9:16's safe zone is the union of what
// Instagram Reels and TikTok cover; a 4:5 or 1:1 feed post has no overlay
// but the platforms' crop of its edges in a grid or a reels placement, so
// smaller margins.
var Formats = []Format{
	{Name: Format916, Width: FrameWidth, Height: FrameHeight, SafeZone: DefaultSafeZone, UpperY: 300, LowerB: 520, PhoneTop: 312, PhoneScreenW: 540, For: "Instagram Reels, TikTok, YouTube Shorts, Facebook Reels"},
	{Name: Format45, Width: 1080, Height: 1350, SafeZone: SafeZone{Top: 100, Bottom: 150, Left: 60, Right: 60}, UpperY: 180, LowerB: 250, PhoneTop: 200, PhoneScreenW: 430, For: "a Facebook or Instagram feed post"},
	{Name: Format11, Width: 1080, Height: 1080, SafeZone: SafeZone{Top: 80, Bottom: 120, Left: 60, Right: 60}, UpperY: 150, LowerB: 200, PhoneTop: 180, PhoneScreenW: 340, For: "a square feed post"},
}

// FormatNames are the formats' names in order.
func FormatNames() []string {
	var n []string
	for _, f := range Formats {
		n = append(n, f.Name)
	}
	return n
}

// LookupFormat is the format by name; "" is the default.
func LookupFormat(name string) (Format, bool) {
	if name == "" {
		name = DefaultFormat
	}
	for _, f := range Formats {
		if f.Name == name {
			return f, true
		}
	}
	return Format{}, false
}

// Size is the format's frame, e.g. 1080x1350.
func (f Format) Size() string { return fmt.Sprintf("%dx%d", f.Width, f.Height) }

// Aspect is width over height.
func (f Format) Aspect() float64 { return float64(f.Width) / float64(f.Height) }

// QABounds are QA bound overrides, in a template's reel.json qa: or a
// storyboard's qa:. A field left out keeps the bound before it.
type QABounds struct {
	MinSeconds   *float64  `json:"min_seconds,omitempty"`
	MaxSeconds   *float64  `json:"max_seconds,omitempty"`
	PlanSlack    *float64  `json:"plan_slack_seconds,omitempty"`
	LUFS         *float64  `json:"lufs,omitempty"`
	LUFSSlack    *float64  `json:"lufs_slack,omitempty"`
	BlackSeconds *float64  `json:"black_seconds,omitempty"`
	StillSeconds *float64  `json:"still_seconds,omitempty"`
	CueSlack     *float64  `json:"cue_slack_seconds,omitempty"`
	SpeechSlack  *float64  `json:"speech_slack_seconds,omitempty"`
	SafeZone     *SafeZone `json:"safe_zone,omitempty"`
	// The owner's reel rules (voice-pace, frozen-frames, repeated-shot,
	// ending, ai-label): see Bounds.
	PaceMin          *float64   `json:"pace_min_wps,omitempty"`
	PaceMax          *float64   `json:"pace_max_wps,omitempty"`
	PaceStep         *float64   `json:"pace_step_wps,omitempty"`
	StillNoise       *float64   `json:"still_noise,omitempty"`
	StillEnd         *bool      `json:"still_end,omitempty"`
	RepeatDifference *float64   `json:"repeat_difference,omitempty"`
	EndTail          *float64   `json:"end_tail_seconds,omitempty"`
	EndText          *bool      `json:"end_text,omitempty"`
	FadeDrop         *float64   `json:"fade_drop_lu,omitempty"`
	AILabel          *bool      `json:"ai_label,omitempty"`
	AIWatermark      *Watermark `json:"ai_watermark,omitempty"`
}

// Watermark is where an AI video tool puts its watermark on its clips, as
// fractions (0 to 1) of the clip's own frame.
type Watermark struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// SafeZone is the margins, in pixels on the reel's frame, that the
// platforms' own UI covers: captions stay inside them.
type SafeZone struct {
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

// Bounds are the QA bounds in force and where each came from.
type Bounds struct {
	MinSeconds   float64  `json:"min_seconds"`
	MaxSeconds   float64  `json:"max_seconds"`
	PlanSlack    float64  `json:"plan_slack_seconds"`
	LUFS         float64  `json:"lufs"`
	LUFSSlack    float64  `json:"lufs_slack"`
	BlackSeconds float64  `json:"black_seconds"`
	StillSeconds float64  `json:"still_seconds"`
	CueSlack     float64  `json:"cue_slack_seconds"`
	SpeechSlack  float64  `json:"speech_slack_seconds"`
	SafeZone     SafeZone `json:"safe_zone"`
	// PaceMin and PaceMax are the words per second a narrated scene keeps
	// to; PaceStep the most two neighbouring narrated scenes may differ (0:
	// no step check).
	PaceMin  float64 `json:"pace_min_wps"`
	PaceMax  float64 `json:"pace_max_wps"`
	PaceStep float64 `json:"pace_step_wps"`
	// StillNoise is freezedetect's noise: how much two frames may differ
	// (0 to 1) and still count as the same. StillEnd lets the last scene
	// stand still as a card (the cta, a scene with no clips, an image);
	// false holds all of it to still_seconds: it moves to the end.
	StillNoise float64 `json:"still_noise"`
	StillEnd   bool    `json:"still_end"`
	// RepeatDifference is how close (mean pixel difference, 0 to 1) two
	// clips' sampled frames may be before they count as the same shot;
	// below 0: no frame comparison.
	RepeatDifference float64 `json:"repeat_difference"`
	// EndTail is the least time after the last word; EndText asks for the
	// last scene's own on-screen text; FadeDrop is how far (LU) the sound
	// falls at the end of a reel with music (0: no fade check).
	EndTail  float64 `json:"end_tail_seconds"`
	EndText  bool    `json:"end_text"`
	FadeDrop float64 `json:"fade_drop_lu"`
	// AILabel asks every reel for the label; without it only a reel with
	// an AI clip. AIWatermark is where the AI clips' watermark sits.
	AILabel     bool              `json:"ai_label"`
	AIWatermark Watermark         `json:"ai_watermark"`
	From        map[string]string `json:"from"`
}

// DefaultSafeZone is the union of what Instagram Reels and TikTok cover on
// a 1080x1920 frame: the top bar, the caption, music and button area at the
// bottom, and the like/comment/share column on the right.
var DefaultSafeZone = SafeZone{Top: 220, Bottom: 420, Left: 60, Right: 140}

// DefaultBounds are the kit's bounds for a 9:16 reel (docs/reels.md#qa).
func DefaultBounds() Bounds { return DefaultBoundsFor(Formats[0]) }

// DefaultBoundsFor are the kit's bounds for a format: its safe zone.
func DefaultBoundsFor(f Format) Bounds {
	b := Bounds{
		MinSeconds: 5, MaxSeconds: 90, PlanSlack: 0.5,
		LUFS: -14, LUFSSlack: 2, BlackSeconds: 0.2, StillSeconds: 2,
		CueSlack: 0.15, SpeechSlack: 0.25, SafeZone: f.SafeZone,
		PaceMin: 1, PaceMax: 6, PaceStep: 0,
		StillNoise: freezeNoise, StillEnd: true,
		RepeatDifference: 0.03,
		EndTail:          0.3, EndText: false, FadeDrop: 10,
		AILabel: false, AIWatermark: KlingWatermark,
		From: map[string]string{},
	}
	for _, k := range boundKeys {
		b.From[k] = "default"
	}
	return b
}

// KlingWatermark is where Kling puts its watermark: the bottom right.
var KlingWatermark = Watermark{X: 0.7, Y: 0.88, W: 0.3, H: 0.12}

var boundKeys = []string{"min_seconds", "max_seconds", "plan_slack_seconds", "lufs", "lufs_slack", "black_seconds", "still_seconds", "cue_slack_seconds", "speech_slack_seconds", "safe_zone",
	"pace_min_wps", "pace_max_wps", "pace_step_wps", "still_noise", "still_end", "repeat_difference", "end_tail_seconds", "end_text", "fade_drop_lu", "ai_label", "ai_watermark"}

// Apply lays overrides from src (e.g. "reel.json", "storyboard") over b.
func (b *Bounds) Apply(o *QABounds, src string) {
	if o == nil {
		return
	}
	set := func(dst *float64, v *float64, key string) {
		if v != nil {
			*dst = *v
			b.From[key] = src
		}
	}
	set(&b.MinSeconds, o.MinSeconds, "min_seconds")
	set(&b.MaxSeconds, o.MaxSeconds, "max_seconds")
	set(&b.PlanSlack, o.PlanSlack, "plan_slack_seconds")
	set(&b.LUFS, o.LUFS, "lufs")
	set(&b.LUFSSlack, o.LUFSSlack, "lufs_slack")
	set(&b.BlackSeconds, o.BlackSeconds, "black_seconds")
	set(&b.StillSeconds, o.StillSeconds, "still_seconds")
	set(&b.CueSlack, o.CueSlack, "cue_slack_seconds")
	set(&b.SpeechSlack, o.SpeechSlack, "speech_slack_seconds")
	if o.SafeZone != nil {
		b.SafeZone = *o.SafeZone
		b.From["safe_zone"] = src
	}
	set(&b.PaceMin, o.PaceMin, "pace_min_wps")
	set(&b.PaceMax, o.PaceMax, "pace_max_wps")
	set(&b.PaceStep, o.PaceStep, "pace_step_wps")
	set(&b.StillNoise, o.StillNoise, "still_noise")
	set(&b.RepeatDifference, o.RepeatDifference, "repeat_difference")
	set(&b.EndTail, o.EndTail, "end_tail_seconds")
	set(&b.FadeDrop, o.FadeDrop, "fade_drop_lu")
	flag := func(dst *bool, v *bool, key string) {
		if v != nil {
			*dst = *v
			b.From[key] = src
		}
	}
	flag(&b.StillEnd, o.StillEnd, "still_end")
	flag(&b.EndText, o.EndText, "end_text")
	flag(&b.AILabel, o.AILabel, "ai_label")
	if o.AIWatermark != nil {
		b.AIWatermark = *o.AIWatermark
		b.From["ai_watermark"] = src
	}
}

// problems checks the overrides; a safe zone against frame f.
func (o *QABounds) problems(at string, f Format) []Problem {
	var ps []Problem
	for _, f := range []struct {
		key string
		v   *float64
	}{{"min_seconds", o.MinSeconds}, {"max_seconds", o.MaxSeconds}, {"plan_slack_seconds", o.PlanSlack}, {"lufs_slack", o.LUFSSlack}, {"black_seconds", o.BlackSeconds}, {"cue_slack_seconds", o.CueSlack}, {"speech_slack_seconds", o.SpeechSlack},
		{"pace_min_wps", o.PaceMin}, {"pace_max_wps", o.PaceMax}, {"pace_step_wps", o.PaceStep}, {"end_tail_seconds", o.EndTail}, {"fade_drop_lu", o.FadeDrop}} {
		if f.v != nil && *f.v < 0 {
			ps = append(ps, Problem{at + "." + f.key, fmt.Sprintf("want 0 or above, got %g", *f.v)})
		}
	}
	if v := o.StillSeconds; v != nil && *v <= 0 {
		ps = append(ps, Problem{at + ".still_seconds", fmt.Sprintf("want seconds above 0, got %g: every frame stands still that long", *v)})
	}
	if v := o.StillNoise; v != nil && (*v <= 0 || *v >= 1) {
		ps = append(ps, Problem{at + ".still_noise", fmt.Sprintf("want a fraction between 0 and 1 (ffmpeg's freezedetect n), got %g", *v)})
	}
	if v := o.RepeatDifference; v != nil && *v >= 1 {
		ps = append(ps, Problem{at + ".repeat_difference", fmt.Sprintf("want a fraction below 1 (below 0: no frame comparison), got %g: every two shots would match", *v)})
	}
	if o.PaceMin != nil && o.PaceMax != nil && *o.PaceMax < *o.PaceMin {
		ps = append(ps, Problem{at + ".pace_max_wps", "below pace_min_wps"})
	}
	if w := o.AIWatermark; w != nil && (w.X < 0 || w.Y < 0 || w.W <= 0 || w.H <= 0 || w.X+w.W > 1.0001 || w.Y+w.H > 1.0001) {
		ps = append(ps, Problem{at + ".ai_watermark", "x, y, w, h are fractions of the clip's frame: the box inside 0 to 1"})
	}
	if o.MinSeconds != nil && o.MaxSeconds != nil && *o.MaxSeconds < *o.MinSeconds {
		ps = append(ps, Problem{at + ".max_seconds", "below min_seconds"})
	}
	if z := o.SafeZone; z != nil && (z.Top < 0 || z.Bottom < 0 || z.Left < 0 || z.Right < 0 || z.Top+z.Bottom >= float64(f.Height) || z.Left+z.Right >= float64(f.Width)) {
		ps = append(ps, Problem{at + ".safe_zone", fmt.Sprintf("margins are 0 or above and leave room on the %s frame (format %s)", f.Size(), f.Name)})
	}
	return ps
}

// ProjectQAFile is a project's own QA bounds, the same fields as a qa:
// block, laid over the kit's defaults before a template's reel.json qa:
// and a storyboard's qa:. Its path is from the project's root.
const ProjectQAFile = "reels/qa.json"

// LoadQABounds reads a project's QA bounds file; unknown fields are refused.
func LoadQABounds(path string) (*QABounds, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var o QABounds
	if err := dec.Decode(&o); err != nil {
		return nil, fmt.Errorf("%s: %w (the fields are a storyboard's qa: ones, docs/reels.md#qa)", path, err)
	}
	return &o, nil
}

// Problems checks the bounds against the frame f, each path under at.
func (o *QABounds) Problems(at string, f Format) []Problem { return o.problems(at, f) }
