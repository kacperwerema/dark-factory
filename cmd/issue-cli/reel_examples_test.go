package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"github.com/kacperwerema/dark-factory/internal/reel"
	"github.com/kacperwerema/dark-factory/internal/standin"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

// TestVideoDepartmentTemplateCarriesTheDefaults: department add video
// writes the bundled workflow, reel-legal.yaml and social.env.example into
// a new project, byte for byte, and the env example holds names only.
func TestVideoDepartmentTemplateCarriesTheDefaults(t *testing.T) {
	proj := installVideo(t)
	wf, err := workflowupgrade.ReadTemplate("video")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{"workflows/video.yaml": wf}
	for _, f := range []string{"reel-legal.yaml", "social.env.example"} {
		b, err := templates.FS.ReadFile("departments/video/" + f)
		if err != nil {
			t.Fatal(err)
		}
		want["departments/video/"+f] = b
	}
	for rel, b := range want {
		got, err := os.ReadFile(filepath.Join(proj.Root(), filepath.FromSlash(rel)))
		if err != nil || string(got) != string(b) {
			t.Errorf("department add video didn't write the bundled %s (%v)", rel, err)
		}
	}
	env := string(want["departments/video/social.env.example"])
	assign := regexp.MustCompile(`^([A-Z][A-Z0-9_]*)=(.*)$`)
	names := map[string]bool{}
	for _, l := range strings.Split(env, "\n") {
		m := assign.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		names[m[1]] = true
		if m[2] != "" {
			t.Errorf("social.env.example gives %s a value: %q", m[1], m[2])
		}
	}
	// Every name a direct publisher reads is listed, beside a Keychain item.
	for _, n := range []string{"META_PAGE_TOKEN", "META_APP_ID", "META_APP_SECRET", "TIKTOK_CLIENT_KEY", "TIKTOK_CLIENT_SECRET", "TIKTOK_REFRESH_TOKEN", "TIKTOK_ACCESS_TOKEN", "PINTEREST_ACCESS_TOKEN", "PINTEREST_APP_ID", "PINTEREST_APP_SECRET", "PINTEREST_REFRESH_TOKEN"} {
		if !names[n] {
			t.Errorf("social.env.example lacks %s", n)
		}
	}
	assertContains(t, env, "keychain:meta-page-token")
	assertContains(t, env, "never reads this file")
}

// exampleStoryDir is the worked example set in the bundled reel template.
const exampleStoryDir = "reel/examples/story"

// TestExampleStoryboardRenders: each storyboard of the worked example set
// validates, renders through issue-cli reel render (a stand-in renderer
// under the bundled template's reel.json, on ffmpeg-made media at the
// paths it names) and passes reel qa with the template's own rules. The
// set is a made-up product's (brand "Brand", no Polish copy), and clip-prompts.json holds each
// AI clip's prompt as the storyboards do.
func TestExampleStoryboardRenders(t *testing.T) {
	entries, err := fs.ReadDir(templates.FS, exampleStoryDir)
	if err != nil {
		t.Fatal(err)
	}
	// A project's own copy is Polish and its brand its own: the set's
	// brand is "Brand" (checked below) and no file has a Polish letter.
	private := regexp.MustCompile(`[ąćęłńśźżĄĆĘŁŃŚŹŻ]`)
	var boards []string
	for _, e := range entries {
		b, _ := templates.FS.ReadFile(path.Join(exampleStoryDir, e.Name()))
		if m := private.FindString(string(b)); m != "" {
			t.Errorf("%s has %q: the example set is a made-up product's, in English and Spanish", e.Name(), m)
		}
		if strings.HasPrefix(e.Name(), "storyboard") && strings.HasSuffix(e.Name(), ".json") {
			boards = append(boards, e.Name())
		}
	}
	if len(boards) != 3 {
		t.Fatalf("storyboards = %v, want 9:16, 4:5 and captions-en", boards)
	}
	var prompts struct {
		Clips map[string]struct{ Path, Prompt string } `json:"clips"`
	}
	b, _ := templates.FS.ReadFile(path.Join(exampleStoryDir, "clip-prompts.json"))
	if err := json.Unmarshal(b, &prompts); err != nil {
		t.Fatal(err)
	}
	byPath := map[string]string{}
	for _, c := range prompts.Clips {
		byPath[c.Path] = c.Prompt
	}

	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not on PATH")
		}
	}
	asLead(t)
	proj := outputsProject(t)
	old := reelMemCheck
	t.Cleanup(func() { reelMemCheck = old })
	reelMemCheck = func() (bool, bool, string) { return true, false, "ok" }
	tmpl := standinReelTemplate(t)

	for _, name := range boards {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			data, _ := templates.FS.ReadFile(path.Join(exampleStoryDir, name))
			sb := filepath.Join(dir, name)
			mustWrite(t, sb, string(data))
			// The media first: Load reads the word lists.
			var named reel.Storyboard
			if err := json.Unmarshal(data, &named); err != nil {
				t.Fatal(err)
			}
			exampleMedia(t, dir, &named)
			s, err := reel.Load(sb)
			if err != nil {
				t.Fatal(err)
			}
			if s.Brand.Name != "Brand" || s.CTA.Handle != "@brand" {
				t.Errorf("brand %q, handle %q: the example set is a made-up product's (\"Brand\", @brand)", s.Brand.Name, s.CTA.Handle)
			}
			for _, sc := range s.Scenes {
				for _, c := range sc.Clips {
					if c.AIGenerated && byPath[c.Path] != c.Prompt {
						t.Errorf("clip %s: clip-prompts.json has %q, the storyboard %q", c.Path, byPath[c.Path], c.Prompt)
					}
				}
			}
			mp4 := filepath.Join(dir, strings.TrimSuffix(name, ".json")+".mp4")
			ctx, out := goalsCtx(t, proj, false)
			if err := runReel(ctx, []string{"validate", sb}); err != nil {
				t.Fatalf("validate: %v\n%s", err, out)
			}
			ctx, out = goalsCtx(t, proj, false)
			if err := runReel(ctx, []string{"render", sb, "--template", tmpl}); err != nil {
				t.Fatalf("render: %v\n%s", err, out)
			}
			assertContains(t, out.String(), "✓ Rendered "+mp4)
			ctx, out = goalsCtx(t, proj, false)
			if err := runReel(ctx, []string{"qa", mp4, "--storyboard", sb, "--template", tmpl}); err != nil {
				t.Fatalf("qa: %v\n%s", err, out)
			}
			assertContains(t, out.String(), "QA: pass (12 checks)")
			// Every part the set shows reached the plan: the label, a stamp on each
			// of the hook's three cuts.
			assertContains(t, out.String(), " 1 label, 3 stamp)")
		})
	}
}

// standinReelTemplate is the bundled reel template's reel.json (its
// compositions and qa: rules) with a stand-in render command: a moving
// test picture of the plan's size and length, as Remotion would write.
func standinReelTemplate(t *testing.T) string {
	t.Helper()
	b, err := templates.FS.ReadFile("reel/reel.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	standin.Write(t, filepath.Join(dir, "render.sh"), `exec ffmpeg -hide_banner -loglevel error -nostdin -y -f lavfi -i "testsrc2=s=$4x$5:r=30" -t "$3" -c:v libx264 -preset ultrafast -pix_fmt yuv420p "$2"
`)
	cfg["render"] = []string{"./render.sh", "{composition}", "{out}", "{duration}", "{width}", "{height}"}
	out, _ := json.Marshal(cfg)
	mustWrite(t, filepath.Join(dir, "reel.json"), string(out))
	return dir
}

// exampleMedia makes every file storyboard s names under dir: each clip a
// test pattern of its own (reel qa's repeated-shot tells them apart), each
// narration a tone as long as its words at 2.2 words a second with its
// word list, and the music bed.
func exampleMedia(t *testing.T, dir string, s *reel.Storyboard) {
	t.Helper()
	ff := func(out string, args ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		args = append(append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}, args...), out)
		if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, b)
		}
	}
	// Flat colours of one brightness read as one shot: a different
	// test pattern for each clip.
	patterns := []string{"testsrc", "smptebars", "rgbtestsrc", "mandelbrot", "testsrc2", "smptehdbars", "pal75bars"}
	made := map[string]bool{}
	for _, sc := range s.Scenes {
		for _, c := range sc.Clips {
			if made[c.Path] {
				continue
			}
			made[c.Path] = true
			src := patterns[(len(made)-1)%len(patterns)]
			ff(filepath.Join(dir, c.Path), "-f", "lavfi", "-i", src+"=s=540x960:r=30", "-t", "5", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p")
		}
		if n := sc.Narration; n != nil {
			words := strings.Fields(n.Text)
			var list []map[string]any
			for i, w := range words {
				start := 0.1 + float64(i)*0.45
				list = append(list, map[string]any{"word": w, "start": start, "end": start + 0.4})
			}
			wj, _ := json.Marshal(list)
			al := filepath.Join(dir, filepath.FromSlash(n.Alignment))
			if err := os.MkdirAll(filepath.Dir(al), 0o755); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, al, string(wj))
			secs := float64(len(words)) * 0.45
			ff(filepath.Join(dir, filepath.FromSlash(n.Audio)), "-f", "lavfi", "-i", fmt.Sprintf("sine=f=330:d=%.2f", secs), "-af", "adelay=100|100,apad=pad_dur=0.1", "-ar", "44100")
		}
	}
	if s.Music != nil {
		ff(filepath.Join(dir, filepath.FromSlash(s.Music.Path)), "-f", "lavfi", "-i", "sine=f=110:d=20", "-ar", "44100")
	}
}
