package reel

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/jsonfile"
	"github.com/kacperwerema/dark-factory/internal/standin"
)

// These tests run the real ffmpeg (skipped without it, as on the public
// CI) and a stand-in renderer in place of Remotion: no Chrome, no network.

// standinRenderer is a template's render command: a moving picture of
// the plan's size for the plan's length, as Remotion would write the frames.
const standinRenderer = `exec ffmpeg -hide_banner -loglevel error -nostdin -y -f lavfi -i "testsrc2=s=$4x$5:r=30" -t "$3" -c:v libx264 -preset ultrafast -pix_fmt yuv420p "$2"
`

func needFFmpeg(t *testing.T) Tools {
	t.Helper()
	tools, err := FindTools()
	if err != nil {
		t.Skip("no ffmpeg:", err)
	}
	return tools
}

func ff(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

// fixtureTemplate is a template folder whose render command is the stand-in.
func fixtureTemplate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	standin.Write(t, filepath.Join(dir, "render.sh"), standinRenderer)
	writeFile(t, dir, TemplateConfigFile, `{"render": ["./render.sh", "{composition}", "{out}", "{duration}", "{width}", "{height}"],
		"compositions": {"hook-list": "HookList", "before-after": "BeforeAfter", "app-demo": "AppDemo"}}`)
	return dir
}

// fixtureReel is a hook-list storyboard with real audio: each narration a
// 1.2 s tone after 0.1 s of silence, timed by its word list, and a music bed.
func fixtureReel(t *testing.T) (dir, sb string) {
	t.Helper()
	dir = t.TempDir()
	fixtureMedia(t, dir)
	m := storyboardFor(ShapeHookList)
	m["music"] = map[string]any{"path": "bed.mp3", "licence": map[string]any{"source": "library", "ref": "t-1"}, "duck": true, "volume_db": -20}
	m["scenes"].([]any)[1].(map[string]any)["clips"] = []any{map[string]any{"source": "owner", "path": "clip.mp4"}}
	data, _ := json.Marshal(m)
	return dir, writeFile(t, dir, "sb.json", string(data))
}

// fixturePartsReel is partsStoryboard in format f with fixtureReel's real
// audio and clips: a label, a stamped hook of three cuts, a phone scene.
func fixturePartsReel(t *testing.T, f string) (dir, sb string) {
	t.Helper()
	dir = t.TempDir()
	fixtureMedia(t, dir)
	writeFile(t, dir, "no.json", `[{"word":"One,","start":0.1,"end":0.3},{"word":"no.","start":0.35,"end":0.5},{"word":"two,","start":0.55,"end":0.7},{"word":"no.","start":0.75,"end":0.9},{"word":"three,","start":0.95,"end":1.1},{"word":"no.","start":1.15,"end":1.3}]`)
	m := partsStoryboard(f)
	m["music"] = map[string]any{"path": "bed.mp3", "licence": map[string]any{"source": "library", "ref": "t-1"}, "duck": true, "volume_db": -20}
	data, _ := json.Marshal(m)
	data = []byte(strings.NewReplacer(`"media/ai.mp4"`, `"clip.mp4"`, `"media/ai2.mp4"`, `"clip2.mp4"`, `"media/app.mp4"`, `"app.mp4"`).Replace(string(data)))
	return dir, writeFile(t, dir, "sb.json", string(data))
}

// fixtureMedia writes the narration tone, the music bed and a clip in dir.
func fixtureMedia(t *testing.T, dir string) {
	t.Helper()
	ff(t, "-f", "lavfi", "-i", "sine=f=330:d=1.2", "-af", "adelay=100|100,apad=pad_dur=0.1", "-ar", "44100", filepath.Join(dir, "n.mp3"))
	ff(t, "-f", "lavfi", "-i", "sine=f=110:d=3", "-ar", "44100", filepath.Join(dir, "bed.mp3"))
	ff(t, "-f", "lavfi", "-i", "color=c=0x885522:s=540x960:r=30", "-t", "2", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", filepath.Join(dir, "clip.mp4"))
	// A second shot: repeated-shot fails one file in two scenes.
	ff(t, "-f", "lavfi", "-i", "color=c=0x2255aa:s=540x960:r=30", "-t", "2", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", filepath.Join(dir, "clip2.mp4"))
	ff(t, "-f", "lavfi", "-i", "color=c=0x33aa44:s=540x960:r=30", "-t", "2", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", filepath.Join(dir, "app.mp4"))
	writeFile(t, dir, "w.json", `[{"word":"One","start":0.1,"end":0.4},{"word":"two","start":0.45,"end":0.8},{"word":"three.","start":0.85,"end":1.3}]`)
}

func renderFixture(t *testing.T, tools Tools) (*Storyboard, *Result, string) {
	t.Helper()
	return renderStoryboard(t, tools, fixtureReel)
}

func renderStoryboard(t *testing.T, tools Tools, fixture func(*testing.T) (string, string)) (*Storyboard, *Result, string) {
	t.Helper()
	dir, sb := fixture(t)
	s, err := Load(sb)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := fixtureTemplate(t)
	res, err := Render(context.Background(), s, RenderOptions{Template: tmpl, Out: filepath.Join(dir, "out", "reel.mp4"), Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	return s, res, tmpl
}

func qa(t *testing.T, tools Tools, s *Storyboard, file, plan, narration string) *Report {
	t.Helper()
	ctx := context.Background()
	fresh, err := BuildPlan(s, tools.AudioSeconds(ctx))
	if err != nil {
		t.Fatal(err)
	}
	in := QAInput{File: file, Fresh: fresh, Narration: narration, Bounds: DefaultBoundsFor(s.Frame())}
	if plan != "" {
		if in.Drawn, err = LoadPlan(plan); err != nil {
			t.Fatal(err)
		}
	}
	r, err := RunQA(ctx, tools, in, time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRenderWritesAQAPassingReel(t *testing.T) {
	tools := needFFmpeg(t)
	t.Run("9:16", func(t *testing.T) { renderPasses(t, tools) })
}

// A storyboard using every part (clips, phone, label, stamps) renders and
// passes QA in 9:16 and in 4:5; the 4:5 one at 1080x1350, its aspect checked.
func TestRenderPartsPassQAInEachFormat(t *testing.T) {
	tools := needFFmpeg(t)
	for _, c := range []struct {
		format        string
		width, height int
		aspect        string
	}{{"9:16", 1080, 1920, "0.5625"}, {"4:5", 1080, 1350, "0.8"}} {
		t.Run(c.format, func(t *testing.T) {
			s, res, _ := renderStoryboard(t, tools, func(t *testing.T) (string, string) { return fixturePartsReel(t, c.format) })
			pr, err := tools.Probe(context.Background(), res.Out)
			if err != nil {
				t.Fatal(err)
			}
			if pr.Width != c.width || pr.Height != c.height {
				t.Fatalf("%s rendered %dx%d", c.format, pr.Width, pr.Height)
			}
			plan, err := LoadPlan(res.PlanFile)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Label == nil || len(plan.Scenes[0].Stamps) != 3 || len(plan.Scenes[0].Clips) != 3 || plan.Scenes[1].Clips[0].Source != SourceAppRecording || plan.Layout.Phone.W == 0 {
				t.Fatalf("the plan lacks a part: label %+v, hook %+v, layout %+v", plan.Label, plan.Scenes[0], plan.Layout)
			}
			r := qa(t, tools, s, res.Out, res.PlanFile, res.Narration)
			if !r.Pass {
				t.Fatalf("QA failed:\n%s", r.Summary())
			}
			for _, ch := range r.Checks {
				if ch.Name == CheckAspect && !strings.Contains(ch.Bound+ch.Measured, c.aspect) {
					t.Errorf("aspect check = %+v, want %s", ch, c.aspect)
				}
				if ch.Name == CheckSafeZone && !strings.Contains(ch.Measured, "1 label, 3 stamp") {
					t.Errorf("safe-zone did not read the parts: %+v", ch)
				}
			}
		})
	}
}

func renderPasses(t *testing.T, tools Tools) {
	s, res, tmpl := renderFixture(t, tools)
	ctx := context.Background()
	pr, err := tools.Probe(ctx, res.Out)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Width != 1080 || pr.Height != 1920 || pr.VideoCodec != "h264" || pr.AudioCodec != "aac" {
		t.Fatalf("probe = %+v", pr)
	}
	if math.Abs(pr.Duration-res.Plan.Duration) > 0.1 {
		t.Errorf("duration %g, plan %g", pr.Duration, res.Plan.Duration)
	}
	out, err := tools.ffmpeg(ctx, "-i", res.Out, "-vn", "-af", "ebur128=framelog=quiet", "-f", "null", "-")
	if err != nil {
		t.Fatal(err)
	}
	if l, err := ParseLoudness(out); err != nil || math.Abs(l+14) > 1 {
		t.Errorf("loudness %g LUFS (%v), want -14 ±1", l, err)
	}
	// The narration starts at each scene's start (+0.1 s, the silence in
	// the audio file): the stem's speech onsets.
	sil, err := tools.ffmpeg(ctx, "-i", res.Narration, "-af", "silencedetect=noise=-40dB:d=0.1", "-f", "null", "-")
	if err != nil {
		t.Fatal(err)
	}
	speech := ParseSpeech(sil, res.Plan.Duration)
	for _, sc := range res.Plan.Scenes {
		if on := Onset(speech, sc.Start, 0.05); math.Abs(on-(sc.Start+0.1)) > 0.05 {
			t.Errorf("scene %s at %.2f s: speech from %.2f s", sc.ID, sc.Start, on)
		}
	}
	// The plan is the template's props: cues, frames, media staged in public/.
	plan, err := LoadPlan(res.PlanFile)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Composition != "HookList" || len(plan.Cues) != 4 || plan.Frames != res.Plan.Frames {
		t.Errorf("plan = %+v", plan)
	}
	if src := plan.Scenes[1].Clips[0].Src; src != "reel-reel/01-clip.mp4" {
		t.Errorf("clip src = %q", src)
	} else if _, err := os.Stat(filepath.Join(tmpl, "public", src)); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(strings.TrimSuffix(res.Out, ".mp4") + ".raw.mp4"); err == nil {
		t.Error("the raw render is left behind")
	}
	r := qa(t, tools, s, res.Out, res.PlanFile, res.Narration)
	if !r.Pass {
		t.Fatalf("QA failed:\n%s", r.Summary())
	}
}

func TestQAFailsBadReels(t *testing.T) {
	tools := needFFmpeg(t)
	s, res, _ := renderFixture(t, tools)
	dir := t.TempDir()
	derived := func(name string, args ...string) string {
		out := filepath.Join(dir, name+".mp4")
		ff(t, append(append([]string{"-i", res.Out}, args...), "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", out)...)
		return out
	}
	editPlan := func(name string, edit func(*Plan)) string {
		p, err := LoadPlan(res.PlanFile)
		if err != nil {
			t.Fatal(err)
		}
		edit(p)
		path := filepath.Join(dir, name+".plan.json")
		if err := jsonfile.Write(path, p, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	offset := filepath.Join(dir, "offset.mp4")
	ff(t, "-i", res.Out, "-i", res.Narration, "-filter_complex", "[1:a]adelay=500|500,volume=9.2dB,atrim=0:"+formatSecs(res.Plan.Duration)+"[a]", "-map", "0:v", "-map", "[a]", "-c:v", "copy", "-c:a", "aac", offset)
	for _, c := range []struct {
		name, file, plan, narration, want string
	}{
		{"too short", derived("short", "-t", "4"), res.PlanFile, res.Narration, CheckDuration},
		{"square", derived("square", "-vf", "scale=1080:1080,setsar=1"), res.PlanFile, res.Narration, CheckAspect},
		{"loud", derived("loud", "-af", "volume=8dB"), res.PlanFile, res.Narration, CheckLoudness},
		{"black", derived("black", "-vf", "drawbox=enable='between(t,2,2.6)':color=black:t=fill"), res.PlanFile, res.Narration, CheckBlack},
		{"caption under the bar", res.Out, editPlan("box", func(p *Plan) { p.Cues[0].Box.Y = 1650 }), res.Narration, CheckSafeZone},
		{"cue off its words", res.Out, editPlan("cue", func(p *Plan) { p.Cues[2].Start += 0.4 }), res.Narration, CheckSync},
		{"audio offset", offset, res.PlanFile, "", CheckSync},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := qa(t, tools, s, c.file, c.plan, c.narration)
			f := failed(r.Checks)
			if r.Pass || len(f) == 0 || f[0] != c.want {
				t.Fatalf("failed %v, want %s first:\n%s", f, c.want, r.Summary())
			}
		})
	}
}

// The frozen-frames check on real files: scenes hook 0-4 s and a 4-8 s show
// a clip, b 8-12 s is a title card and cta 12-16 s the end card.
func TestQAFindsFrozenFrames(t *testing.T) {
	tools := needFFmpeg(t)
	dir := t.TempDir()
	fixtureMedia(t, dir)
	writeFile(t, dir, "pic.png", "x")
	board := func(name, clip string) *Storyboard {
		m := storyboardFor(ShapeHookList)
		delete(m, "music")
		scenes := m["scenes"].([]any)
		for i, sc := range scenes {
			sc.(map[string]any)["duration"] = 4.0
			if i < 2 {
				sc.(map[string]any)["clips"] = []any{map[string]any{"source": "owner", "path": "clip.mp4"}}
			}
		}
		scenes[1].(map[string]any)["clips"] = []any{map[string]any{"source": "owner", "path": clip}}
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		s, err := Load(writeFile(t, dir, name, string(data)))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	video, image := board("video.json", "clip2.mp4"), board("image.json", "pic.png")
	res, err := Render(context.Background(), video, RenderOptions{Template: fixtureTemplate(t), Out: filepath.Join(dir, "reel.mp4"), Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	// derived re-encodes the render through filter; "" is the render itself.
	derived := func(t *testing.T, name, filter string) string {
		if filter == "" {
			return res.Out
		}
		out := filepath.Join(dir, name+".mp4")
		ff(t, "-i", res.Out, "-vf", filter, "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "copy", out)
		return out
	}
	// still holds the frame at from until to; captions changes the caption
	// box (90,1272 840x128) every half second, as words do over a shot.
	still := func(from, to string) string { return "select='not(between(t," + from + "," + to + "))',fps=30" }
	const captions = ",drawbox=x=90:y=1272:w=840:h=128:color=black:t=fill,drawbox=enable='lt(mod(t,1),0.5)':x=110:y=1300:w=700:h=70:color=white:t=fill"
	const shade = "drawbox=enable='between(t,2,2.6)':color=black:t=fill"
	// Each case encodes its own file and runs its QA beside the others: one
	// at a time the eight ffmpeg passes took 14 s.
	for i, c := range []struct {
		name   string
		filter string // applied to the render; "" is the render as it is
		s      *Storyboard
		want   string // the one check that fails; "" passes
		detail string
	}{
		{"motion", "", video, "", "frozen-frames: none (bound"},
		{"4 s still", still("4.02", "7.98"), video, CheckFrozen, "frozen 4.00-8.00 s (4.00 s) in scene a (clip2.mp4)"},
		{"4 s still under captions", still("4.02", "7.98") + captions, video, CheckFrozen, "frozen 4.00-8.00 s (4.00 s) in scene a (clip2.mp4)"},
		{"motion under captions", "fps=30" + captions, video, "", "frozen-frames: none (bound"},
		{"an image clip", still("4.02", "7.98"), image, "", "frozen-frames: none (1 the storyboard asks for)"},
		{"a title card and the end card, to the end", still("8.02", "99") + ",tpad=stop_mode=clone:stop_duration=9,trim=0:16", video, "", "frozen-frames: none (1 the storyboard asks for)"},
		{"black", shade, video, CheckBlack, "black 2.00-2.6"},
		{"dark, but for its captions", shade + captions, video, "", "frozen-frames: none (bound"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := derived(t, fmt.Sprintf("case%d", i), c.filter)
			r := qa(t, tools, c.s, file, res.PlanFile, res.Narration)
			f := strings.Join(failed(r.Checks), ",")
			if f != c.want {
				t.Fatalf("failed %q, want %q:\n%s", f, c.want, r.Summary())
			}
			if !strings.Contains(r.Summary(), c.detail) {
				t.Errorf("the report lacks %q:\n%s", c.detail, r.Summary())
			}
			if !strings.Contains(r.Markdown(), "| frozen-frames | ") {
				t.Errorf("the report's table lacks frozen-frames:\n%s", r.Markdown())
			}
		})
	}
}

func formatSecs(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// The owner's-rules checks on real files: a clip's file in two scenes, a
// copy of it under another name, a music bed cut off at the end, and a
// 0.5 s freeze that the kit's 2 s misses and a project's 0.4 s catches.
func TestQARulesOnRealFiles(t *testing.T) {
	tools := needFFmpeg(t)
	dir := t.TempDir()
	fixtureMedia(t, dir)
	data, err := os.ReadFile(filepath.Join(dir, "clip.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "same.mp4", string(data))
	board := func(name, a, b string) *Storyboard {
		m := storyboardFor(ShapeHookList)
		m["music"] = map[string]any{"path": "bed.mp3", "licence": map[string]any{"source": "library", "ref": "t-1"}, "duck": true, "volume_db": -20}
		scenes := m["scenes"].([]any)
		scenes[1].(map[string]any)["clips"] = []any{map[string]any{"source": "owner", "path": a}}
		scenes[2].(map[string]any)["clips"] = []any{map[string]any{"source": "owner", "path": b}}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		s, err := Load(writeFile(t, dir, name, string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	good := board("good.json", "clip.mp4", "clip2.mp4")
	res, err := Render(context.Background(), good, RenderOptions{Template: fixtureTemplate(t), Out: filepath.Join(dir, "reel.mp4"), Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	cut := filepath.Join(dir, "cut.mp4")
	ff(t, "-i", res.Out, "-f", "lavfi", "-i", "sine=f=220:d=20", "-map", "0:v", "-map", "1:a", "-af", "volume=8dB", "-c:v", "copy", "-c:a", "aac", "-t", formatSecs(res.Plan.Duration), cut)
	still := filepath.Join(dir, "still.mp4")
	ff(t, "-i", res.Out, "-vf", "select='not(between(t,2.52,2.98))',fps=30", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "copy", still)
	short := DefaultBounds()
	short.StillSeconds, short.StillNoise = 0.4, 0.003
	for _, c := range []struct {
		name   string
		s      *Storyboard
		file   string
		b      Bounds
		want   string
		detail string
	}{
		{"the kit's render", good, res.Out, DefaultBounds(), "", "repeated-shot: none in 2 clips"},
		{"one file in two scenes", board("twice.json", "clip.mp4", "clip.mp4"), res.Out, DefaultBounds(), CheckRepeat, "scene b plays clip.mp4 again, already in scene a"},
		{"a copy under another name", board("copy.json", "clip.mp4", "same.mp4"), res.Out, DefaultBounds(), CheckRepeat, "scene a (clip.mp4 at 1.00 s) and scene b (same.mp4 at 1.00 s) show near-identical frames (difference 0.000"},
		{"the music cut", good, cut, DefaultBounds(), CheckEnding, "the music is cut, not faded out"},
		{"0.5 s still, the kit's 2 s", good, still, DefaultBounds(), "", "frozen-frames: none"},
		{"0.5 s still, 0.4 s", good, still, short, CheckFrozen, "in scene a (clip.mp4)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			fresh, err := BuildPlan(c.s, tools.AudioSeconds(ctx))
			if err != nil {
				t.Fatal(err)
			}
			drawn, err := LoadPlan(res.PlanFile)
			if err != nil {
				t.Fatal(err)
			}
			r, err := RunQA(ctx, tools, QAInput{File: c.file, Fresh: fresh, Drawn: drawn, Narration: res.Narration, Bounds: c.b}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if f := strings.Join(failed(r.Checks), ","); f != c.want {
				t.Fatalf("failed %q, want %q:\n%s", f, c.want, r.Summary())
			}
			if !strings.Contains(r.Summary(), c.detail) {
				t.Errorf("the report lacks %q:\n%s", c.detail, r.Summary())
			}
			if !strings.Contains(r.Summary(), "Sampling: every frame at 30 fps") {
				t.Errorf("no sampling line:\n%s", r.Summary())
			}
		})
	}
}
