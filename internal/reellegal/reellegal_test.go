package reellegal

import (
	"strings"
	"testing"
)

const rulesYAML = `
claims: [odchudz, "boosts immunity", zdrow]
testimonial: ["I lost", "polecam"]
customer_personas: [customer, klientka]
marks: [Garmin, Fitbit]
endorsement: [recommends, partner]
`

func rules(t *testing.T) Rules {
	t.Helper()
	r, err := ParseRules([]byte(rulesYAML))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// clean is a declarations section a reel with no face and no music passes on.
const clean = `
- music: none
- ai_content: no
- face: none
`

func rulesOf(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rule)
	}
	return strings.Join(out, ",")
}

func TestParseRules(t *testing.T) {
	r := rules(t)
	if len(r.Claims) != 3 || len(r.Testimonial) != 2 || len(r.CustomerPersonas) != 2 || len(r.Marks) != 2 || len(r.Endorsement) != 2 {
		t.Fatalf("rules %+v", r)
	}
	if _, err := ParseRules([]byte("customer_personas: [x]\n")); err == nil || !strings.Contains(err.Error(), "no claims") {
		t.Errorf("an empty rules file: %v", err)
	}
	if _, err := ParseRules([]byte("claims: [unclosed\n")); err == nil || !strings.HasPrefix(err.Error(), "rules file: ") {
		t.Errorf("bad YAML: %v", err)
	}
}

func TestParseDeclarations(t *testing.T) {
	d := ParseDeclarations(`
## Legal check
- music: <track or none>
- [x] **Face**: avatar
* ai_label: ` + "`yes`" + `
persona: presenter
- not a key line
- two words: dropped
- : no key
- face: real
- claim: Boosts immunity = EU register entry 123
- claim: zdrowie = ?
- claim: <phrase> = <auth>
- claim: odchudzanie = <its authorisation>
`)
	if d.Get("music") != "" {
		t.Errorf("a <placeholder> value counts as set: %q", d.Get("music"))
	}
	if d.Get("face") != "avatar" {
		t.Errorf("face = %q: the first set value wins", d.Get("face"))
	}
	if d.Get("ai_label") != "yes" || d.Get("persona") != "presenter" {
		t.Errorf("values %v", d.Values)
	}
	if _, ok := d.Values["two words"]; ok {
		t.Error("a key with a space was read")
	}
	if len(d.Claims) != 1 || d.Claims["boosts immunity"] != "EU register entry 123" {
		t.Errorf("claims %v: only an authorised one counts", d.Claims)
	}
}

func TestCheckCleanPasses(t *testing.T) {
	in := Input{Script: "A calm walk through the app's diary.", Decl: ParseDeclarations(clean), Rules: rules(t)}
	if fs := Check(in); len(fs) != 0 {
		t.Fatalf("findings on a clean reel: %v", fs)
	}
}

func TestCheckEmptyDeclarations(t *testing.T) {
	fs := Check(Input{Script: "Nothing to see.", Decl: ParseDeclarations(""), Rules: rules(t)})
	if got := rulesOf(fs); got != "music,ai-label,persona" {
		t.Fatalf("findings %s: %v", got, fs)
	}
	for _, f := range fs {
		if !strings.Contains(f.String(), " — add `") {
			t.Errorf("finding %q has no fix", f)
		}
	}
}

func TestCheckClaims(t *testing.T) {
	script := "Zdrowa kolacja! Odchudzanie bez stresu. It boosts   immunity. Niezdrowe? No."
	fs := Check(Input{Script: script, Decl: ParseDeclarations(clean), Rules: rules(t)})
	if got := rulesOf(fs); got != "claims,claims,claims" {
		t.Fatalf("findings %s: %v", got, fs)
	}
	// "niezdrowe" holds "zdrow" mid-word: not a match.
	for _, f := range fs {
		if strings.Contains(f.Problem, "niezdrow") {
			t.Errorf("mid-word match: %v", f)
		}
	}
	decl := ParseDeclarations(clean + "- claim: odchudzanie = Annex: low fat\n- claim: boosts immunity = EU reg 1\n- claim: zdrowa kolacja = EU reg 2\n")
	if fs := Check(Input{Script: script, Decl: decl, Rules: rules(t)}); len(fs) != 0 {
		t.Fatalf("authorised claims still held: %v", fs)
	}
}

func TestCheckMusic(t *testing.T) {
	r := rules(t)
	track := ParseDeclarations("- music: Song A\n- music_licence: tbd\n- ai_content: no\n- face: none\n")
	fs := Check(Input{Decl: track, Rules: r})
	if len(fs) != 1 || fs[0].Rule != "music" || !strings.Contains(fs[0].Problem, `"Song A" has no licence`) {
		t.Fatalf("findings %v", fs)
	}
	licensed := ParseDeclarations("- music: Song A\n- music_licence: Epidemic, ads ok\n- ai_content: no\n- face: none\n")
	if fs := Check(Input{Decl: licensed, Rules: r}); len(fs) != 0 {
		t.Fatalf("a licensed track held: %v", fs)
	}
}

func TestCheckAILabel(t *testing.T) {
	r := rules(t)
	for _, tc := range []struct{ decl, want string }{
		{"- music: none\n- ai_content: yes\n- face: none\n", "ai-label"},
		{"- music: none\n- ai_content: tak\n- ai_label: tak\n- face: none\n", ""},
		// An avatar is AI content even when ai_content says no.
		{"- music: none\n- ai_content: no\n- face: avatar\n- persona: presenter\n- consent: c.pdf\n", "ai-label"},
	} {
		fs := Check(Input{Decl: ParseDeclarations(tc.decl), Rules: r, FileOK: func(string) bool { return true }})
		if got := rulesOf(fs); got != tc.want {
			t.Errorf("%q: findings %s, want %s (%v)", tc.decl, got, tc.want, fs)
		}
	}
}

func TestCheckTestimonial(t *testing.T) {
	fs := Check(Input{Script: "I lost 5 kg in a month. Polecam!", Decl: ParseDeclarations(clean), Rules: rules(t)})
	if got := rulesOf(fs); got != "testimonial,testimonial" {
		t.Fatalf("findings %s: %v", got, fs)
	}
}

func TestCheckFace(t *testing.T) {
	r := rules(t)
	base := "- music: none\n- ai_content: no\n- face: real\n"
	have := map[string]bool{"consents/ola.pdf": true}
	fileOK := func(p string) bool { return have[p] }
	for _, tc := range []struct {
		decl   string
		fileOK func(string) bool
		want   string
		says   string
	}{
		{base, fileOK, "persona,consent", "no persona: line"},
		{base + "- persona: Zadowolona Klientka\n- consent: consents/ola.pdf\n", fileOK, "persona", "presents the face as a customer"},
		{base + "- persona: presenter\n- consent: consents/missing.pdf\n", fileOK, "consent", "is not a file in the project"},
		{base + "- persona: presenter\n- consent: consents/ola.pdf\n", nil, "consent", "is not a file in the project"},
		{base + "- persona: presenter\n- consent: consents/ola.pdf\n", fileOK, "", ""},
	} {
		fs := Check(Input{Decl: ParseDeclarations(tc.decl), Rules: r, FileOK: tc.fileOK})
		if got := rulesOf(fs); got != tc.want {
			t.Errorf("%q: findings %s, want %s (%v)", tc.decl, got, tc.want, fs)
			continue
		}
		if tc.says != "" && !strings.Contains(fs[0].Problem, tc.says) {
			t.Errorf("%q: problem %q, want %q", tc.decl, fs[0].Problem, tc.says)
		}
	}
}

func TestCheckTrademark(t *testing.T) {
	r := rules(t)
	endorsed := Check(Input{Script: "Garmin recommends our app.", Decl: ParseDeclarations(clean), Rules: r})
	if len(endorsed) != 1 || endorsed[0].Rule != "trademark" || !strings.Contains(endorsed[0].Problem, "implies") {
		t.Fatalf("endorsement: %v", endorsed)
	}
	// An endorsement always holds, even with a disclaimer.
	if fs := Check(Input{Script: "Garmin recommends our app.", Decl: ParseDeclarations(clean + "- disclaimer: Not affiliated\n"), Rules: r}); len(fs) != 1 {
		t.Fatalf("endorsement with a disclaimer: %v", fs)
	}
	bare := Check(Input{Script: "Syncs with Fitbit. And Garmin.", Decl: ParseDeclarations(clean), Rules: r})
	if len(bare) != 1 || !strings.Contains(bare[0].Problem, `"fitbit" is named with no disclaimer`) {
		t.Fatalf("bare mark: %v", bare)
	}
	if fs := Check(Input{Script: "Syncs with Fitbit.", Decl: ParseDeclarations(clean + "- disclaimer: Not affiliated\n"), Rules: r}); len(fs) != 0 {
		t.Fatalf("a mark with a disclaimer held: %v", fs)
	}
}

func TestStoryboardText(t *testing.T) {
	got, err := StoryboardText([]byte(`{
		"title": "Zdrowa kolacja",
		"scenes": [
			{"id": "s1", "text": "Polecam", "src": "clips/zdrowie.mp4", "bg_color": "#fff"},
			{"caption": "Bez stresu", "voice_file": "v.mp3", "n": 3, "on": true}
		],
		"font": "Inter"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	// Keys in sorted order (scenes before title), file, id, colour and
	// font values left out.
	if want := "Polecam\nBez stresu\nZdrowa kolacja\n"; got != want {
		t.Fatalf("StoryboardText = %q, want %q", got, want)
	}
	if _, err := StoryboardText([]byte("{")); err == nil {
		t.Error("bad JSON read")
	}
}

func TestFold(t *testing.T) {
	if got := fold("  Zdrowa\tŁÓDŹ  café’s \n Ñ "); got != "zdrowa lodz cafe's \n n" {
		t.Errorf("fold = %q", got)
	}
}

func TestMatchesWordStart(t *testing.T) {
	text := fold("Niezdrowe, potem zdrowe. 2zdrowe")
	if got := matches(text, []string{"zdrow", "", "zdrow", "brak"}); len(got) != 1 || got[0] != "zdrow" {
		t.Errorf("matches = %v", got)
	}
	if atWordStart(fold("niezdrowe 2zdrowe"), "zdrow") {
		t.Error("a match after a letter or digit counts")
	}
	if !atWordStart("zdrowe", "zdrow") {
		t.Error("a match at the start does not count")
	}
}

func TestValueWords(t *testing.T) {
	for _, v := range []string{"yes", "Y", "true", "tak"} {
		if !yes(v) {
			t.Errorf("yes(%q) = false", v)
		}
	}
	for _, v := range []string{"no", "N", "false", "nie", "none"} {
		if !no(v) {
			t.Errorf("no(%q) = false", v)
		}
	}
	for _, v := range []string{"", "?", "Unknown", "TBD", "todo", "n/a", "none yet", "nie wiem"} {
		if !isUnknown(v) {
			t.Errorf("isUnknown(%q) = false", v)
		}
	}
	if yes("maybe") || no("maybe") || isUnknown("Epidemic") {
		t.Error("an ordinary value reads as a word")
	}
}

// TestCheckAnswerWithNote: a yes/no/none answer may carry a note in
// trailing brackets, and consent: none with a real face is no consent, not a
// missing file (another project's reel had "face: none (person only from behind)").
func TestCheckAnswerWithNote(t *testing.T) {
	r := rules(t)
	real := "- music: none\n- ai_content: no\n- face: real\n- persona: presenter\n"
	for _, tc := range []struct{ decl, want, says string }{
		{"- music: none\n- ai_content: no\n- face: none (person only from behind)\n- consent: none\n", "", ""},
		{"- music: None (silence)\n- ai_content: No (all filmed)\n- face: none\n", "", ""},
		{"- music: none\n- ai_content: yes (AI voice)\n- ai_label: yes (in the caption)\n- face: none\n", "", ""},
		// Only a bracketed note: a title that starts with "No," is a track.
		{"- music: No, Woman, No Cry\n- ai_content: no\n- face: none\n", "music", "has no licence"},
		{real + "- consent: none\n", "consent", "a face with no consent"},
		{real + "- consent: no (not asked yet)\n", "consent", "a face with no consent"},
	} {
		fs := Check(Input{Decl: ParseDeclarations(tc.decl), Rules: r})
		if got := rulesOf(fs); got != tc.want {
			t.Errorf("%q: findings %s, want %s (%v)", tc.decl, got, tc.want, fs)
			continue
		}
		if tc.says != "" && !strings.Contains(fs[0].Problem, tc.says) {
			t.Errorf("%q: problem %q, want %q", tc.decl, fs[0].Problem, tc.says)
		}
	}
}
