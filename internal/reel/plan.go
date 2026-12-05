package reel

import (
	"fmt"
	"math"
	"strings"
)

// Plan is what the kit works out from a storyboard: when each scene
// starts and how long it runs, every narrated word on the reel's clock,
// the caption cues and their boxes. Render writes it as the template's
// props (<reel>.plan.json); QA reads it back, so the captions it checks are
// the ones the template drew. The template's src/types.ts declares the same
// fields (TestPlanFieldsMatchTemplateTypes).
type Plan struct {
	Version     int    `json:"version"`
	Shape       string `json:"shape"`
	Composition string `json:"composition,omitempty"`
	Title       string `json:"title"`
	// Language is the voice's (the storyboard's language); on-screen text
	// follows Captions.Language.
	Language string `json:"language,omitempty"`
	// Format is the storyboard's format; Width and Height its frame.
	Format   string  `json:"format,omitempty"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	FPS      int     `json:"fps"`
	Duration float64 `json:"duration"`
	// Frames is Duration at FPS, what the template's composition runs.
	Frames int   `json:"frames"`
	Brand  Brand `json:"brand"`
	CTA    CTA   `json:"cta"`
	// Layout is where the parts sit on the frame; Label the disclosure
	// drawn over the whole reel, if the storyboard has one.
	Layout   Layout       `json:"layout"`
	Label    *PlanLabel   `json:"label,omitempty"`
	Captions PlanCaptions `json:"captions"`
	Scenes   []PlanScene  `json:"scenes"`
	Cues     []Cue        `json:"cues"`
	Music    *PlanMusic   `json:"music,omitempty"`
}

// PlanCaptions is the caption style the template draws with.
type PlanCaptions struct {
	Style    string `json:"style"`
	Position string `json:"position"`
	FontSize int    `json:"font_size"`
	// Language is the captions' language (captions.language, else the
	// voice's); the template sets it on the caption box.
	Language string `json:"language,omitempty"`
}

// PlanScene is a scene on the reel's clock.
type PlanScene struct {
	ID        string         `json:"id"`
	Role      string         `json:"role"`
	Start     float64        `json:"start"`
	Duration  float64        `json:"duration"`
	From      int            `json:"from"`
	Frames    int            `json:"frames"`
	Text      string         `json:"text,omitempty"`
	Clips     []PlanClip     `json:"clips,omitempty"`
	Narration *PlanNarration `json:"narration,omitempty"`
	Stamps    []PlanStamp    `json:"stamps,omitempty"`
}

// PlanClip is a clip; Src is relative to the template's public folder
// once render copied it (Remotion's staticFile()), File the file on disk.
type PlanClip struct {
	Source      string  `json:"source"`
	Src         string  `json:"src"`
	File        string  `json:"file"`
	Start       float64 `json:"start,omitempty"`
	End         float64 `json:"end,omitempty"`
	AIGenerated bool    `json:"ai_generated,omitempty"`
	// From and Frames are the clip's share of its scene (parts.go
	// splitClips); Rate its playback speed, below 1 to fill the share.
	From   int     `json:"from"`
	Frames int     `json:"frames"`
	Rate   float64 `json:"rate"`
}

// PlanNarration is a scene's narration placed on the reel's clock.
type PlanNarration struct {
	Text  string  `json:"text"`
	Voice string  `json:"voice"`
	File  string  `json:"file"`
	Start float64 `json:"start"`
	// Seconds is the audio file's length.
	Seconds float64 `json:"seconds"`
	Words   []Word  `json:"words"`
}

// PlanMusic is the music bed.
type PlanMusic struct {
	File     string  `json:"file"`
	VolumeDB float64 `json:"volume_db"`
	Duck     bool    `json:"duck"`
}

// Cue is one caption on screen: its words (indexes into the scene's
// narration words), its time on the reel's clock and its box. A cue from a
// caption line timed by seconds, not words, is Timed, with From and To -1.
type Cue struct {
	Scene string  `json:"scene"`
	Text  string  `json:"text"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	From  int     `json:"from_word"`
	To    int     `json:"to_word"`
	Timed bool    `json:"timed,omitempty"`
	Box   Box     `json:"box"`
}

// Frame is the plan's format: by name, else by its size (a plan written
// before formats), else 9:16.
func (p *Plan) Frame() Format {
	if f, ok := LookupFormat(p.Format); ok && p.Format != "" {
		return f
	}
	for _, f := range Formats {
		if f.Width == p.Width && f.Height == p.Height {
			return f
		}
	}
	return Formats[0]
}

// Caption layout across a 1080-wide frame; the upper and lower boxes'
// heights come from the format.
const (
	captionX    = 90
	captionW    = 840
	captionPad  = 24
	tailSeconds = 0.4 // silence after a narration before the next scene
	defaultFont = 64
	defaultFPS  = 30
)

// AudioSeconds is how long an audio file is (ffprobe in render and QA, a
// fixed table in tests).
type AudioSeconds func(path string) (float64, error)

// BuildPlan works out the plan. A scene runs its planned duration, or its
// narration plus a short tail when that is longer.
func BuildPlan(s *Storyboard, audio AudioSeconds) (*Plan, error) {
	f := s.Frame()
	p := &Plan{
		Version: Version, Shape: s.Shape, Title: s.Title, Language: s.Language,
		Format: f.Name, Width: f.Width, Height: f.Height, FPS: defaultFPS,
		Brand: s.Brand, CTA: s.CTA, Layout: layoutFor(f, s.zone()),
		Captions: PlanCaptions{Style: s.Captions.Style, Position: s.Captions.Position, FontSize: s.Captions.FontSize, Language: s.Captions.Language},
	}
	if p.Captions.Language == "" {
		p.Captions.Language = s.Language
	}
	if p.Captions.Style == "" {
		p.Captions.Style = "words"
	}
	if p.Captions.Position == "" {
		p.Captions.Position = "lower"
	}
	if p.Captions.FontSize == 0 {
		p.Captions.FontSize = defaultFont
	}
	if s.Label != "" {
		p.Label = &PlanLabel{Text: s.Label, Box: labelBox(s.Label, p.Layout)}
	}
	if p.Brand.Logo != "" {
		p.Brand.Logo = s.Resolve(p.Brand.Logo)
	}
	maxWords := s.Captions.MaxWords
	if maxWords == 0 {
		maxWords = 3
		if p.Captions.Style == "lines" {
			maxWords = 8
		}
	}
	start := 0.0
	for _, sc := range s.Scenes {
		ps := PlanScene{ID: sc.ID, Role: sc.Role, Start: start, Duration: sc.Duration, Text: sc.Text}
		var lens []float64
		for _, c := range sc.Clips {
			ps.Clips = append(ps.Clips, PlanClip{Source: c.Source, File: s.Resolve(c.Path), Src: c.Path, Start: c.Start, End: c.End, AIGenerated: c.AIGenerated})
			lens = append(lens, clipLength(c))
		}
		if n := sc.Narration; n != nil && n.Audio != "" && n.Alignment != "" {
			file := s.Resolve(n.Audio)
			secs, err := audio(file)
			if err != nil {
				return nil, fmt.Errorf("scene %s: narration audio %s: %w", sc.ID, n.Audio, err)
			}
			words, err := LoadWords(s.Resolve(n.Alignment))
			if err != nil {
				return nil, fmt.Errorf("scene %s: %w", sc.ID, err)
			}
			on := make([]Word, len(words))
			for i, w := range words {
				on[i] = Word{Word: w.Word, Start: round3(start + w.Start), End: round3(start + w.End)}
			}
			ps.Narration = &PlanNarration{Text: n.Text, Voice: n.Voice, File: file, Start: start, Seconds: secs, Words: on}
			if need := secs + tailSeconds; need > ps.Duration {
				ps.Duration = need
			}
			if len(sc.Captions) == 0 {
				p.Cues = append(p.Cues, cues(sc.ID, on, maxWords, p.Captions, s.Captions.Box, f)...)
			}
		}
		if len(sc.Captions) > 0 {
			var on []Word
			if ps.Narration != nil {
				on = ps.Narration.Words
			}
			lc, err := lineCues(sc.ID, sc.Captions, on, start, sc.Duration, p.Captions, s.Captions.Box, f)
			if err != nil {
				return nil, err
			}
			p.Cues = append(p.Cues, lc...)
		}
		ps.Duration = round3(ps.Duration)
		ps.From = int(math.Round(start * float64(p.FPS)))
		ps.Frames = int(math.Round(ps.Duration * float64(p.FPS)))
		splitClips(ps.Clips, lens, ps.Frames, p.FPS)
		if sc.Stamp != nil {
			planStamps(&ps, sc.Stamp, f, p.FPS)
		}
		p.Scenes = append(p.Scenes, ps)
		start = round3(start + ps.Duration)
	}
	p.Duration = start
	p.Frames = int(math.Round(start * float64(p.FPS)))
	if m := s.Music; m != nil {
		vol := m.VolumeDB
		if vol == 0 {
			vol = -18
		}
		p.Music = &PlanMusic{File: s.Resolve(m.Path), VolumeDB: vol, Duck: m.Duck}
	}
	return p, nil
}

// cues groups a scene's words into captions of up to max words, breaking
// after a word that ends a phrase.
func cues(scene string, words []Word, max int, style PlanCaptions, custom *Box, f Format) []Cue {
	var out []Cue
	from := 0
	for i := range words {
		end := i == len(words)-1 || i-from+1 >= max || endsPhrase(words[i].Word)
		if !end {
			continue
		}
		var parts []string
		for _, w := range words[from : i+1] {
			parts = append(parts, w.Word)
		}
		text := strings.Join(parts, " ")
		out = append(out, Cue{Scene: scene, Text: text, Start: words[from].Start, End: words[i].End, From: from, To: i, Box: captionBox(text, style, custom, f)})
		from = i + 1
	}
	return out
}

func endsPhrase(w string) bool {
	return strings.ContainsAny(w[len(w)-1:], ".,!?;:")
}

// captionBox is where a cue's text sits: lines wrap at the box's width
// (an average glyph is about 0.55 of the font size), on frame f.
func captionBox(text string, style PlanCaptions, custom *Box, f Format) Box {
	if style.Position == "custom" && custom != nil {
		return *custom
	}
	fs := float64(style.FontSize)
	perLine := math.Max(1, math.Floor((captionW-2*captionPad)/(fs*0.55)))
	lines := math.Max(1, math.Ceil(float64(len([]rune(text)))/perLine))
	h := math.Round(lines*fs*1.25 + 2*captionPad)
	b := Box{X: captionX, W: captionW, H: h}
	switch style.Position {
	case "upper":
		b.Y = f.UpperY
	case "middle":
		b.Y = math.Round((float64(f.Height) - h) / 2)
	default:
		b.Y = float64(f.Height) - f.LowerB - h
	}
	return b
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
