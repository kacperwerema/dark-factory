// Package brandprofile is a project's brand profile: the facts every
// department's work needs about the brand, in one checked file,
// departments/brand.yaml under the project root. Name and tagline; branding
// (colours, fonts, logo); voice (tone, style, do and don't, how each TTS
// voice must say a word); the USP; the ICP; the legal lines a piece carries;
// and the longer docs it rests on (Marketing's brand.md and icp.md).
//
// Parse checks a profile against the schema: an unknown key, a wrong type, a
// missing required field, a colour that isn't hex or a path that isn't there
// is a Problem naming the field by its path (icp[0].who). Brief renders a
// valid profile for one department's briefing. docs/brand-profile.md names
// every field. Plain Go over one file: no shell, no network.
package brandprofile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// File is where a project's profile lives, relative to the project root:
// beside the departments' own folders, shared by all of them.
const File = "departments/brand.yaml"

// Version is the schema version a profile names in version:.
const Version = 1

// ErrNone is Load's error when the project has no profile.
var ErrNone = errors.New("no brand profile")

// Profile is a project's brand profile.
type Profile struct {
	Version  int      `yaml:"version"`
	Name     string   `yaml:"name"`
	Tagline  string   `yaml:"tagline"`
	Branding Branding `yaml:"branding"`
	Voice    Voice    `yaml:"voice"`
	USP      []string `yaml:"usp"`
	ICP      []ICP    `yaml:"icp"`
	Legal    Legal    `yaml:"legal"`
	Sources  []string `yaml:"sources"`
}

// Branding is how the brand looks.
type Branding struct {
	Colors Colors `yaml:"colors"`
	Fonts  Fonts  `yaml:"fonts"`
	// Logo is a path relative to the project root.
	Logo string `yaml:"logo"`
}

// Colors are hex colours (#rgb, #rrggbb or #rrggbbaa).
type Colors struct {
	Primary    string `yaml:"primary"`
	Accent     string `yaml:"accent"`
	Text       string `yaml:"text"`
	Background string `yaml:"background"`
}

// Fonts are font family names.
type Fonts struct {
	Heading string `yaml:"heading"`
	Body    string `yaml:"body"`
}

// Voice is how the brand speaks.
type Voice struct {
	Tone          string          `yaml:"tone"`
	Style         string          `yaml:"style"`
	Do            []string        `yaml:"do"`
	Dont          []string        `yaml:"dont"`
	Pronunciation []Pronunciation `yaml:"pronunciation"`
}

// Pronunciation is how one TTS voice must be given a word: Say goes into the
// TTS text only; captions and copy keep Word.
type Pronunciation struct {
	Word string `yaml:"word"`
	Say  string `yaml:"say"`
	// Voice is the voice it was checked with (a placement or a voice id);
	// empty means every voice.
	Voice string `yaml:"voice"`
	// Checked is the take or date it was heard right on.
	Checked string `yaml:"checked"`
}

// ICP is one segment of the ideal customer profile.
type ICP struct {
	Who     string `yaml:"who"`
	Problem string `yaml:"problem"`
	Where   string `yaml:"where"`
}

// Legal holds the lines a piece must carry.
type Legal struct {
	Disclaimers []Disclaimer `yaml:"disclaimers"`
}

// Disclaimer is one legal line; For names the department keys it applies to,
// empty for every department.
type Disclaimer struct {
	Text string   `yaml:"text"`
	For  []string `yaml:"for"`
}

// Problem is one way a profile breaks the schema.
type Problem struct {
	// Field is the field's path: name, voice.tone, icp[0].who.
	Field string
	Msg   string
}

func (p Problem) String() string { return p.Field + ": " + p.Msg }

// Error joins problems into one error, nil for none.
func Error(ps []Problem) error {
	if len(ps) == 0 {
		return nil
	}
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = p.String()
	}
	return fmt.Errorf("%s is invalid: %s", File, strings.Join(parts, "; "))
}

// Path is the profile's absolute path under root.
func Path(root string) string { return filepath.Join(root, filepath.FromSlash(File)) }

// Load reads and checks root's profile. ErrNone when there is none; a read
// error as is; otherwise the profile and its problems.
func Load(root string) (Profile, []Problem, error) {
	data, err := os.ReadFile(Path(root))
	if errors.Is(err, os.ErrNotExist) {
		return Profile{}, nil, ErrNone
	}
	if err != nil {
		return Profile{}, nil, err
	}
	p, ps := Parse(data, root)
	return p, ps, nil
}

var (
	hexColor = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	// yaml.v3's strict errors: "line 4: field colour not found in type brandprofile.Branding".
	unknownField = regexp.MustCompile(`line (\d+): field (\S+) not found in type brandprofile\.(\w+)`)
	// "line 7: cannot unmarshal !!str `x` into []string".
	badType = regexp.MustCompile(`line (\d+): cannot unmarshal (.+)`)
)

// Parse checks data against the schema. root, when set, is the project root
// the logo and sources paths must exist under.
func Parse(data []byte, root string) (Profile, []Problem) {
	var p Profile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil && !errors.Is(err, io.EOF) {
		var te *yaml.TypeError
		if !errors.As(err, &te) {
			return p, []Problem{{Field: "(file)", Msg: "not YAML: " + err.Error()}}
		}
		var ps []Problem
		for _, e := range te.Errors {
			ps = append(ps, decodeProblem(data, e))
		}
		return p, ps
	}
	return p, p.check(root)
}

// decodeProblem turns one of yaml's strict errors into a Problem naming the
// key: the field path is read back from the line yaml names.
func decodeProblem(data []byte, e string) Problem {
	if m := unknownField.FindStringSubmatch(e); m != nil {
		return Problem{Field: fieldAt(data, m[1], m[2]), Msg: fmt.Sprintf("unknown key (line %s): %s", m[1], typeHint(m[3]))}
	}
	if m := badType.FindStringSubmatch(e); m != nil {
		return Problem{Field: fieldAt(data, m[1], ""), Msg: fmt.Sprintf("wrong type (line %s): cannot read %s", m[1], m[2])}
	}
	return Problem{Field: "(file)", Msg: e}
}

// typeHint lists the keys a section takes, for an unknown key's message.
func typeHint(typ string) string {
	keys := map[string]string{
		"Profile":       "version, name, tagline, branding, voice, usp, icp, legal, sources",
		"Branding":      "colors, fonts, logo",
		"Colors":        "primary, accent, text, background",
		"Fonts":         "heading, body",
		"Voice":         "tone, style, do, dont, pronunciation",
		"Pronunciation": "word, say, voice, checked",
		"ICP":           "who, problem, where",
		"Legal":         "disclaimers",
		"Disclaimer":    "text, for",
	}[typ]
	if keys == "" {
		return "see docs/brand-profile.md"
	}
	return "this section takes " + keys + " (docs/brand-profile.md)"
}

// fieldAt is the dotted path of the key on line (1-based) of data, found by
// walking the YAML node tree; key "" takes the key whose value is on that
// line. Falls back to key, or "line N".
func fieldAt(data []byte, line, key string) string {
	var n int
	fmt.Sscan(line, &n)
	var root yaml.Node
	if yaml.Unmarshal(data, &root) == nil && len(root.Content) == 1 {
		if path := findLine(root.Content[0], n, key, ""); path != "" {
			return path
		}
	}
	if key != "" {
		return key
	}
	return "line " + line
}

func findLine(n *yaml.Node, line int, key, prefix string) string {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			path := k.Value
			if prefix != "" {
				path = prefix + "." + k.Value
			}
			if k.Line == line && (key == "" || k.Value == key) {
				return path
			}
			if key == "" && v.Line == line && v.Kind == yaml.ScalarNode {
				return path
			}
			if p := findLine(v, line, key, path); p != "" {
				return p
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			path := fmt.Sprintf("%s[%d]", prefix, i)
			if key == "" && c.Line == line && c.Kind == yaml.ScalarNode {
				return path
			}
			if p := findLine(c, line, key, path); p != "" {
				return p
			}
		}
	}
	return ""
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// check is the field rules once the file decoded.
func (p Profile) check(root string) []Problem {
	var ps []Problem
	add := func(field, msg string) { ps = append(ps, Problem{Field: field, Msg: msg}) }
	missing := func(field, what string) { add(field, "missing: "+what) }

	switch {
	case p.Version == 0:
		missing("version", fmt.Sprintf("the schema version, %d", Version))
	case p.Version != Version:
		add("version", fmt.Sprintf("is %d; this issue-cli reads version %d", p.Version, Version))
	}
	if blank(p.Name) {
		missing("name", "the brand's name as written")
	}
	for _, c := range []struct{ k, v string }{{"primary", p.Branding.Colors.Primary}, {"accent", p.Branding.Colors.Accent}, {"text", p.Branding.Colors.Text}, {"background", p.Branding.Colors.Background}} {
		if !blank(c.v) && !hexColor.MatchString(strings.TrimSpace(c.v)) {
			add("branding.colors."+c.k, fmt.Sprintf("%q is not a hex colour (#rgb, #rrggbb or #rrggbbaa)", c.v))
		}
	}
	checkPath := func(field, rel string) {
		rel = strings.TrimSpace(rel)
		if rel == "" {
			return
		}
		if filepath.IsAbs(rel) || strings.HasPrefix(filepath.Clean(filepath.FromSlash(rel)), "..") {
			add(field, fmt.Sprintf("%q must be a path inside the project, relative to its root", rel))
			return
		}
		if root == "" {
			return
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			add(field, fmt.Sprintf("%s is not there (paths are relative to the project root)", rel))
		}
	}
	checkPath("branding.logo", p.Branding.Logo)
	if blank(p.Voice.Tone) {
		missing("voice.tone", "how the brand speaks, one line")
	}
	lines := func(field string, ls []string) {
		for i, l := range ls {
			if blank(l) {
				add(fmt.Sprintf("%s[%d]", field, i), "empty line")
			}
		}
	}
	lines("voice.do", p.Voice.Do)
	lines("voice.dont", p.Voice.Dont)
	for i, pr := range p.Voice.Pronunciation {
		at := fmt.Sprintf("voice.pronunciation[%d]", i)
		if blank(pr.Word) {
			missing(at+".word", "the word as written")
		}
		if blank(pr.Say) {
			missing(at+".say", "the spelling the voice says right")
		}
	}
	if len(p.USP) == 0 {
		missing("usp", "at least one line on what sets the brand apart")
	}
	lines("usp", p.USP)
	if len(p.ICP) == 0 {
		missing("icp", "at least one segment (who:)")
	}
	for i, s := range p.ICP {
		if blank(s.Who) {
			missing(fmt.Sprintf("icp[%d].who", i), "who the segment is")
		}
	}
	for i, d := range p.Legal.Disclaimers {
		at := fmt.Sprintf("legal.disclaimers[%d]", i)
		if blank(d.Text) {
			missing(at+".text", "the line as it must appear")
		}
		lines(at+".for", d.For)
	}
	for i, s := range p.Sources {
		if blank(s) {
			add(fmt.Sprintf("sources[%d]", i), "empty line")
			continue
		}
		checkPath(fmt.Sprintf("sources[%d]", i), s)
	}
	return ps
}

// FieldPaths lists every field of the schema by its path, a list's items
// as name[] (icp[].who): what docs/brand-profile.md names.
func FieldPaths() []string {
	var out []string
	var walk func(t reflect.Type, prefix string)
	walk = func(t reflect.Type, prefix string) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			path := f.Tag.Get("yaml")
			if prefix != "" {
				path = prefix + "." + path
			}
			out = append(out, path)
			ft := f.Type
			if ft.Kind() == reflect.Slice {
				ft = ft.Elem()
				if ft.Kind() == reflect.Struct {
					walk(ft, path+"[]")
				}
				continue
			}
			if ft.Kind() == reflect.Struct {
				walk(ft, path)
			}
		}
	}
	walk(reflect.TypeOf(Profile{}), "")
	return out
}
