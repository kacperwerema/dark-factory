package brandprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Good is a full profile with placeholder values: every field set.
const Good = `version: 1
name: Orchard
tagline: Fresh every week
branding:
  colors: {primary: "#1E88E5", accent: "#FFC107", text: "#fff", background: "#0B1F33CC"}
  fonts: {heading: Inter, body: Source Sans}
  logo: assets/logo.svg
voice:
  tone: Warm and plain, like a neighbour
  style: Short sentences, second person
  do: [Name the benefit first]
  dont: [Promise health results]
  pronunciation:
    - {word: Orchard, say: Or-churd, voice: narrator, checked: take 2}
usp: [Plans the week in two minutes]
icp:
  - {who: Busy parents, problem: No time to plan the week, where: Parenting groups}
legal:
  disclaimers:
    - {text: Not medical advice., for: [video]}
    - {text: Prices include VAT.}
sources: [departments/marketing/brand.md]
`

func goodRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range []string{"assets/logo.svg", "departments/marketing/brand.md"} {
		path := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func fields(ps []Problem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Field)
	}
	return out
}

// A profile missing a required field, or breaking a rule, is refused with
// the field named by its path; a full one passes.
func TestBrandProfileSchemaRefusesAMissingField(t *testing.T) {
	root := goodRoot(t)
	if _, ps := Parse([]byte(Good), root); len(ps) > 0 {
		t.Fatalf("full profile refused: %v", ps)
	}
	cases := []struct {
		name, old, new, field, msg string
	}{
		{"name", "name: Orchard\n", "", "name", "missing"},
		{"version", "version: 1\n", "", "version", "missing"},
		{"future version", "version: 1\n", "version: 2\n", "version", "reads version 1"},
		{"tone", "  tone: Warm and plain, like a neighbour\n", "", "voice.tone", "missing"},
		{"usp", "usp: [Plans the week in two minutes]\n", "", "usp", "missing"},
		{"icp", "icp:\n  - {who: Busy parents, problem: No time to plan the week, where: Parenting groups}\n", "", "icp", "missing"},
		{"icp who", "{who: Busy parents, problem:", "{problem:", "icp[0].who", "missing"},
		{"say", "say: Or-churd, ", "", "voice.pronunciation[0].say", "missing"},
		{"disclaimer text", "{text: Prices include VAT.}", "{for: [video]}", "legal.disclaimers[1].text", "missing"},
		{"colour", `primary: "#1E88E5"`, `primary: blue`, "branding.colors.primary", "not a hex colour"},
		{"logo", "logo: assets/logo.svg", "logo: assets/gone.svg", "branding.logo", "is not there"},
		{"logo outside", "logo: assets/logo.svg", "logo: ../logo.svg", "branding.logo", "inside the project"},
		{"source", "sources: [departments/marketing/brand.md]", "sources: [departments/marketing/icp.md]", "sources[0]", "is not there"},
		{"unknown key", "  fonts: {heading", "  colour: red\n  fonts: {heading", "branding.colour", "unknown key (line 6): this section takes colors, fonts, logo"},
		{"unknown top key", "usp:", "api_key: x\nusp:", "api_key", "unknown key"},
		{"wrong type", "usp: [Plans the week in two minutes]", "usp: {a: b}", "usp", "wrong type"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := strings.Replace(Good, c.old, c.new, 1)
			if data == Good {
				t.Fatalf("case doesn't change the profile: %q", c.old)
			}
			_, ps := Parse([]byte(data), root)
			for _, p := range ps {
				if p.Field == c.field && strings.Contains(p.Msg, c.msg) {
					return
				}
			}
			t.Errorf("want %s: …%s…, got %v", c.field, c.msg, ps)
		})
	}
	if err := Error([]Problem{{"name", "missing: x"}}); err == nil || !strings.Contains(err.Error(), "departments/brand.yaml is invalid: name: missing") {
		t.Errorf("Error: %v", err)
	}
}

func TestLoad(t *testing.T) {
	root := goodRoot(t)
	if _, _, err := Load(root); err != ErrNone {
		t.Fatalf("no file: %v", err)
	}
	if err := os.WriteFile(Path(root), []byte(Good), 0o644); err != nil {
		t.Fatal(err)
	}
	p, ps, err := Load(root)
	if err != nil || len(ps) > 0 || p.Name != "Orchard" {
		t.Fatalf("Load: %v %v %+v", err, ps, p)
	}
}

// A department's brief carries every set field, and only its legal lines.
func TestBriefCarriesTheProfile(t *testing.T) {
	p, ps := Parse([]byte(Good), "")
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	video := Brief(p, "video")
	for _, want := range []string{
		"- Brand: Orchard", "- Tagline: Fresh every week",
		"- Colours: primary #1E88E5, accent #FFC107, text #fff, background #0B1F33CC",
		"- Fonts: heading Inter, body Source Sans", "- Logo: assets/logo.svg",
		"- Voice: Warm and plain", "- Style: Short sentences", "- Do: Name the benefit first", "- Don't: Promise health results",
		"put `say` in the TTS text only", `Orchard → "Or-churd" (narrator, checked take 2)`,
		"- USP: Plans the week in two minutes",
		"  - Busy parents; problem: No time to plan the week; where: Parenting groups",
		"  - Not medical advice.", "  - Prices include VAT.",
		"- Longer docs: departments/marketing/brand.md",
	} {
		if !strings.Contains(video, want) {
			t.Errorf("video brief lacks %q:\n%s", want, video)
		}
	}
	if m := Brief(p, "marketing"); strings.Contains(m, "Not medical advice.") || !strings.Contains(m, "Prices include VAT.") {
		t.Errorf("marketing gets video's legal line, or loses the shared one:\n%s", m)
	}
}

// docs/brand-profile.md names every field of the schema by its path.
func TestBrandProfileDocNamesEveryField(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "brand-profile.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range FieldPaths() {
		if !strings.Contains(string(doc), "`"+path+"`") {
			t.Errorf("docs/brand-profile.md doesn't name `%s`", path)
		}
	}
}

func TestFieldPaths(t *testing.T) {
	got := strings.Join(FieldPaths(), " ")
	for _, want := range []string{"version", "branding.colors.primary", "voice.pronunciation[].say", "icp[].who", "legal.disclaimers[].for", "sources"} {
		if !strings.Contains(" "+got+" ", " "+want+" ") {
			t.Errorf("FieldPaths lacks %s: %s", want, got)
		}
	}
}
