package reel

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const planTypesFile = "../../cmd/issue-cli/templates/reel/src/types.ts"

// TestPlanFieldsMatchTemplateTypes holds the template's types.ts to the Plan
// render writes: the same JSON field names at every depth.
func TestPlanFieldsMatchTemplateTypes(t *testing.T) {
	src, err := os.ReadFile(planTypesFile)
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := planTypesDiff(reflect.TypeFor[Plan](), string(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diffs {
		t.Errorf("%s (internal/reel Plan and %s)", d, planTypesFile)
	}
}

// TestPlanTypesDiffNamesTheField: the comparison goes red for a field on one
// side only, at the top, in a named type and in an inline object.
func TestPlanTypesDiffNamesTheField(t *testing.T) {
	data, err := os.ReadFile(planTypesFile)
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	plan := reflect.TypeFor[Plan]()
	for _, c := range []struct{ name, old, new, want string }{
		{"top, Go only", "\ttitle: string;\n", "", "Plan.title: in Go, not in types.ts"},
		{"top, TS only", "\ttitle: string;\n", "\ttitle: string;\n\tmood?: string;\n", "Plan.mood: in types.ts, not in Go"},
		{"named type, Go only", "\trate: number;\n", "", "Plan.scenes.clips.rate: in Go, not in types.ts"},
		{"named type, TS only", "{x: number;", "{z: number; x: number;", "Plan.cues.box.z: in types.ts, not in Go"},
		{"inline, Go only", "accent?: string; text", "text", "Plan.brand.colors.accent: in Go, not in types.ts"},
		{"inline, TS only", "{text: string; voice", "{tone: string; text: string; voice", "Plan.scenes.narration.tone: in types.ts, not in Go"},
		{"renamed", "font_size: number", "fontSize: number", "Plan.captions.fontSize: in types.ts, not in Go"},
		{"object on one side", "cta: {text: string; url?: string; handle?: string}", "cta: string", "Plan.cta: an object in Go, not in types.ts"},
		{"only in a comment", "\ttitle: string;\n", "\t// title: string;\n", "Plan.title: in Go, not in types.ts"},
	} {
		t.Run(c.name, func(t *testing.T) {
			changed := strings.Replace(src, c.old, c.new, 1)
			if changed == src {
				t.Fatalf("types.ts has no %q to change", c.old)
			}
			diffs, err := planTypesDiff(plan, changed)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(diffs, c.want) {
				t.Errorf("diffs = %q, want %q in them", diffs, c.want)
			}
		})
	}

	// The same with the new field on the Go side.
	type grown struct {
		Title string `json:"title"`
		Mood  string `json:"mood,omitempty"`
		Skip  string `json:"-"`
	}
	diffs, err := planTypesDiff(reflect.TypeFor[grown](), "export type Plan = {title: string};")
	if want := []string{"Plan.mood: in Go, not in types.ts"}; err != nil || !slices.Equal(diffs, want) {
		t.Errorf("grown: %q, %v; want %q", diffs, err, want)
	}
}

// tsType is an object's fields, or a name (or literal) when fields is nil.
type tsType struct {
	name   string
	fields map[string]tsType
}

var (
	tsComment = regexp.MustCompile(`(?s)//[^\n]*|/\*.*?\*/`)
	tsToken   = regexp.MustCompile(`'[^']*'|\w+|[^\s\w]`)
	tsDecl    = regexp.MustCompile(`(?m)^export type (\w+) =`)
)

// planTypesDiff compares goType's JSON fields with src's type Plan.
func planTypesDiff(goType reflect.Type, src string) ([]string, error) {
	src = tsComment.ReplaceAllString(src, "")
	decls := map[string]tsType{}
	for _, m := range tsDecl.FindAllStringSubmatchIndex(src, -1) {
		p := &tsParser{toks: tsToken.FindAllString(src[m[1]:], -1)}
		typ, err := p.parse()
		if err != nil {
			return nil, fmt.Errorf("type %s: %w", src[m[2]:m[3]], err)
		}
		decls[src[m[2]:m[3]]] = typ
	}
	if decls["Plan"].fields == nil {
		return nil, fmt.Errorf("no object type Plan in types.ts")
	}
	return diffFields("Plan", goType, decls["Plan"], decls), nil
}

func diffFields(path string, g reflect.Type, ts tsType, decls map[string]tsType) []string {
	for g.Kind() == reflect.Pointer || g.Kind() == reflect.Slice {
		g = g.Elem()
	}
	if d, ok := decls[ts.name]; ok && ts.fields == nil {
		ts = d
	}
	isObject := g.Kind() == reflect.Struct
	if isObject != (ts.fields != nil) {
		if isObject {
			return []string{path + ": an object in Go, not in types.ts"}
		}
		return []string{path + ": an object in types.ts, not in Go"}
	}
	if !isObject {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, f := range reflect.VisibleFields(g) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || !f.IsExported() || f.Anonymous {
			continue
		}
		if name == "" {
			name = f.Name
		}
		seen[name] = true
		if sub, ok := ts.fields[name]; ok {
			out = append(out, diffFields(path+"."+name, f.Type, sub, decls)...)
		} else {
			out = append(out, path+"."+name+": in Go, not in types.ts")
		}
	}
	for name := range ts.fields {
		if !seen[name] {
			out = append(out, path+"."+name+": in types.ts, not in Go")
		}
	}
	slices.Sort(out)
	return out
}

// tsParser reads the part of TypeScript types.ts declares its types in:
// objects, names, literals, [] and unions. Anything else is an error, so a
// new form is never skipped in silence.
type tsParser struct {
	toks []string
	i    int
}

func (p *tsParser) peek() string {
	if p.i < len(p.toks) {
		return p.toks[p.i]
	}
	return ""
}

func (p *tsParser) accept(tok string) bool {
	if p.peek() != tok {
		return false
	}
	p.i++
	return true
}

var tsWord = regexp.MustCompile(`^(\w+|'[^']*')$`)

// parse reads one type; of a union, the object or the first name that is not
// null or undefined.
func (p *tsParser) parse() (tsType, error) {
	var typ tsType
	for {
		one, err := p.parseOne()
		if err != nil {
			return typ, err
		}
		empty := typ.fields == nil && (typ.name == "" || typ.name == "null" || typ.name == "undefined")
		switch {
		case one.fields != nil && typ.fields != nil:
			return typ, fmt.Errorf("a union of two objects: teach tsParser to read it")
		case empty || one.fields != nil:
			typ = one
		}
		if !p.accept("|") {
			break
		}
	}
	// The type ends at its separator or the object's brace: anything else
	// (&, =>, <...>) is a form this parser does not read.
	if tok := p.peek(); tok != ";" && tok != "," && tok != "}" && tok != "" {
		return typ, fmt.Errorf("unexpected %q after a type: teach tsParser to read it", tok)
	}
	return typ, nil
}

func (p *tsParser) parseOne() (tsType, error) {
	var typ tsType
	if p.accept("{") {
		typ.fields = map[string]tsType{}
		for !p.accept("}") {
			name := p.peek()
			if !tsWord.MatchString(name) {
				return typ, fmt.Errorf("unexpected %q where a field name goes: teach tsParser to read it", name)
			}
			p.i++
			p.accept("?")
			if !p.accept(":") {
				return typ, fmt.Errorf("no : after field %s", name)
			}
			sub, err := p.parse()
			if err != nil {
				return typ, fmt.Errorf("field %s: %w", name, err)
			}
			typ.fields[strings.Trim(name, "'")] = sub
			_ = p.accept(";") || p.accept(",")
		}
	} else {
		if typ.name = p.peek(); !tsWord.MatchString(typ.name) {
			return typ, fmt.Errorf("unexpected %q where a type goes: teach tsParser to read it", typ.name)
		}
		p.i++
	}
	for p.accept("[") {
		if !p.accept("]") {
			return typ, fmt.Errorf("unexpected %q after [: teach tsParser to read it", p.peek())
		}
	}
	return typ, nil
}
