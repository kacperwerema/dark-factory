package viewer

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// jsonRoute is one route that answers JSON: public (a reader outside the
// viewer's own pages depends on its keys, so testdata/json-shapes pins them
// and viewerShapeCases has its case) or internal (only the viewer's own JS
// reads it), with who reads it.
type jsonRoute struct {
	public bool
	why    string
}

// jsonRoutes classifies every route the router answers with JSON, keyed
// "METHOD route" as docs/API/security.md writes the route (<slug> and the
// like for a path part, a leading / for a global route). Report
// o-20261129-a1a5 sorted them; D-1 of this list's issue pins needs-you.json,
// agents.json and lead.json beside rows 1-6. docs/API/overview.md#json-routes
// prints the public ones. A new JSON route goes here, public with a case in
// viewerShapeCases or internal with its reader.
var jsonRoutes = map[string]jsonRoute{
	// Public: rows 1-6 of the report, then D-1's three.
	"GET release.json":                {public: true, why: "issue-cli release reads its rows (cmd/issue-cli/cmd_release.go fetchReleaseRows); internal/checks/lib.sh's stand-in viewer serves it"},
	"GET status.json":                 {public: true, why: "issue-cli status --json prints it (cmd_status.go); dispatch-status-cli.sh compares the two byte for byte"},
	"GET issue/<slug>/approvals.json": {public: true, why: "the issue-approve Claude Code mod (claude-mods/issue-approve/hooks/register.tsx, typed in types/index.d.ts)"},
	"GET /project-for":                {public: true, why: "the issue-approve mod finds its project from its folder (register.tsx)"},
	"POST issue/<slug>/approve":       {public: true, why: "the issue-approve mod approves a gate (register.tsx); the Station's approve button"},
	"POST issue/<slug>/check-script":  {public: true, why: "the issue-approve mod starts the guided checks (register.tsx); the Station's button"},
	"GET needs-you.json":              {public: true, why: "playtest sessions (needs-you.yaml) and internal/checks read it; pinned by D-1"},
	"GET agents.json":                 {public: true, why: "playtest sessions (one-terminal-hints, remove-sub-leads, agent-routing) read it and the CHANGELOG records its keys; pinned by D-1"},
	"GET lead.json":                   {public: true, why: "scripts/security-check.sh and static/ceo-chat.js; pinned by D-1"},
	// Internal: only the viewer's own pages read these.
	"GET issues.json":                     {why: "the list and board pages' JS; security-check.sh and internal/timing only time it: outside the freeze (D-1)"},
	"GET hash":                            {why: "static/workshop.js and page.html poll it as a change signal (cmd/viewer-memory too): outside the freeze (D-1)"},
	"GET connectors.json":                 {why: "the Connectors page's JS (connectors_view.go StateURL): outside the freeze (D-1)"},
	"GET metrics.json":                    {why: "templates/metrics.html: outside the freeze (D-1)"},
	"GET metrics":                         {why: "the Metrics page; handleMetrics answers metrics.json too"},
	"GET /debug/pprof/":                   {why: "a refusal (refuseNonOwner) only; the profiles are pprof's"},
	"GET /manifest.webmanifest":           {why: "the browser reads the app manifest (push_view.go)"},
	"GET /push":                           {why: "the Phone notifications page (static/push.js)"},
	"POST /push/<action>":                 {why: "static/push.js and the service worker (static/sw.js)"},
	"POST needs-you/approve":              {why: "static/needs-you.js"},
	"GET memory.json":                     {why: "the memory page; agents use issue-cli memory (memory_view.go)"},
	"POST postmortems/undo":               {why: "static/postmortems.js"},
	"POST postmortems/defaults":           {why: "the post-mortems page (postmortem_defaults.go)"},
	"POST postmortems/default-after":      {why: "the post-mortems page (postmortem_defaults.go)"},
	"POST postmortems/mark":               {why: "static/postmortems.js"},
	"POST postmortem/<id>/decide":         {why: "static/postmortem.js"},
	"POST owner-checks/tick":              {why: "static/owner-checks.js, static/yolo-review.js"},
	"GET connections.json":                {why: "the Connections page's JS (connections_view.go JSONURL)"},
	"POST shelf/comment":                  {why: "the shelf reader (shelf_read.go)"},
	"POST shelf/comment/resolve":          {why: "the shelf reader (shelf_read.go)"},
	"POST github/fetch":                   {why: "templates/github.html"},
	"POST github/import":                  {why: "templates/github.html"},
	"GET agents/detail":                   {why: "the Crew page's agent panel (handlers_agents.go)"},
	"POST agents/open":                    {why: "static/crew.js, static/station.js"},
	"POST lead/spawn":                     {why: "templates/_project_actions.html"},
	"POST lead/send":                      {why: "static/ceo-chat.js, static/workshop-retro.js"},
	"POST lead/image":                     {why: "static/ceo-chat.js"},
	"POST lead/file":                      {why: "static/ceo-chat.js"},
	"POST lead/key":                       {why: "the lead chat page (ceo_chat.go)"},
	"POST lead/answer":                    {why: "the lead chat page's question cards (ceo_question.go)"},
	"POST retros/review":                  {why: "static/workshop-retro.js"},
	"POST retros/retro/<id>/status":       {why: "static/workshop-retro.js"},
	"POST retros/bug/<id>/status":         {why: "static/workshop-retro.js"},
	"POST owner-steps/<id>":               {why: "static/needs-you.js"},
	"POST decisions/challenge/resolve":    {why: "static/needs-you.js"},
	"POST decisions/<ref>/confirm":        {why: "the decisions page (decisions_confirm.go)"},
	"POST decisions/<ref>/renew":          {why: "the decisions page (decisions_expiry.go)"},
	"POST decisions/<ref>/let-go":         {why: "the decisions page (decisions_expiry.go)"},
	"POST docs/<page>/edit-in-nvim":       {why: "static/station.js"},
	"GET issue/<slug>/comments":           {why: "static/station-body.js"},
	"POST issue/<slug>/comments":          {why: "static/station-body.js"},
	"POST issue/<slug>/comments/toggle":   {why: "static/station-body.js"},
	"POST issue/<slug>/comments/delete":   {why: "static/station-body.js"},
	"POST issue/<slug>/data":              {why: "static/station-body.js; agents use issue-cli data"},
	"POST issue/<slug>/data/<id>/status":  {why: "static/station-body.js"},
	"POST issue/<slug>/data/<id>/tier":    {why: "static/station-body.js"},
	"POST issue/<slug>/data/<id>/comment": {why: "static/station-body.js"},
	"DELETE issue/<slug>/data/<id>":       {why: "static/station-body.js"},
	"POST issue/<slug>/dispatch":          {why: "the Station's start button (_workshop_station.html)"},
	"POST issue/<slug>/dispatch/reprompt": {why: "static/station.js"},
	"GET issue/<slug>/dispatch-prompt":    {why: "the dispatch dialog (_project_actions.html)"},
	"POST issue/<slug>/action/<id>":       {why: "templates/_project_actions.html"},
	"POST issue/<slug>/edit-in-nvim":      {why: "static/station.js"},
	"GET issue/<slug>/transition":         {why: "the Station's transition preview (station_more.go)"},
	"POST issue/<slug>/type":              {why: "static/station.js"},
	"GET issue/<slug>/playtest":           {why: "static/playtest-run.js"},
	"POST issue/<slug>/playtest":          {why: "static/playtest-run.js"},
	"POST issue/<slug>/checkbox":          {why: "the Station's boxes (station.go)"},
	"POST issue/<slug>/yolo-review":       {why: "static/yolo-review.js"},
	"POST issue/<slug>/clarify":           {why: "static/needs-you.js, the Station's clarify form"},
	"POST issue/<slug>/partner":           {why: "static/needs-you.js, static/station.js"},
	"POST issue/<slug>/send-back":         {why: "static/needs-you.js, static/station.js"},
	"POST issue/<slug>/delete":            {why: "the Station's delete button"},
	"POST issue/<slug>":                   {why: "the Station's edits (handleUpdateIssue)"},
	"POST yolo/review":                    {why: "static/yolo-review.js"},
	"POST yolo/review/all":                {why: "static/yolo-review.js"},
	"GET yolo.json":                       {why: "static/yolo.js, static/workshop-yolo.js"},
	"POST yolo/<action>":                  {why: "static/yolo.js, static/workshop-yolo.js"},
	"POST jobs/<name>/run":                {why: "the jobs card (jobs_view.go)"},
	"POST autostart/<action>":             {why: "static/crew-all.js"},
	"POST queue/<action>":                 {why: "static/crew-all.js"},
	"GET crew/tail":                       {why: "static/crew-all.js"},
	"POST crew/<action>":                  {why: "static/crew-all.js"},
	"POST action/<id>":                    {why: "templates/_project_actions.html"},
	"POST issues/create":                  {why: "static/workshop-issues.js, static/workshop-health.js"},
	"POST upload":                         {why: "the issue page's attachments"},
}

// jsonRouteKey splits a jsonRoutes key into its method and a sample path
// the inventory's matcher reads (placeholders filled in, as a row's).
func jsonRouteKey(key string) (method, path string, ok bool) {
	method, route, ok := strings.Cut(key, " ")
	if !ok || method != strings.ToUpper(method) {
		return "", "", false
	}
	paths := expandInventoryRoute(route)
	if len(paths) != 1 {
		return "", "", false
	}
	return method, paths[0], true
}

// viewerFuncGraph reads the package's non-test files: each func or method
// (a method's key starts with ".") with the names its body refers to, and
// whether the body itself writes JSON to the response (sets Content-Type
// application/json, or encodes into w).
func viewerFuncGraph(t *testing.T) (graph map[string][]string, writes map[string]bool) {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	graph, writes = map[string][]string{}, map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		pkgs := importNames(f)
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			key := fn.Name.Name
			if fn.Recv != nil {
				key = "." + key
			}
			refs, w := jsonRefs(fn, pkgs) // the whole decl: its parameters are locals
			graph[key] = append(graph[key], refs...)
			writes[key] = writes[key] || w
		}
	}
	return graph, writes
}

// jsonRefs is what a piece of code refers to and whether it writes JSON to
// the response itself. A selector counts as ".name" (a method or field of
// any type: by name), unless it selects from an imported package (pkgs),
// which is no code of this package; a plain name counts where it is called
// or handed on as a value (a func passed to a helper), not as a local
// variable's every use.
func jsonRefs(n ast.Node, pkgs map[string]bool) (refs []string, writes bool) {
	locals := localNames(n)
	value := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok && !locals[id.Name] {
			refs = append(refs, id.Name)
		}
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && pkgs[id.Name] {
				return false
			}
			refs = append(refs, "."+x.Sel.Name)
		case *ast.CompositeLit:
			for _, e := range x.Elts {
				value(e)
			}
		case *ast.AssignStmt:
			for _, e := range x.Rhs {
				value(e)
			}
		case *ast.ReturnStmt:
			for _, e := range x.Results {
				value(e)
			}
		case *ast.CallExpr:
			value(x.Fun)
			for _, a := range x.Args {
				value(a)
			}
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name == "Set" && len(x.Args) == 2 && stringLit(x.Args[0]) == "Content-Type" && strings.HasPrefix(stringLit(x.Args[1]), "application/json") {
				writes = true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "json" && sel.Sel.Name == "NewEncoder" && len(x.Args) == 1 {
				if w, ok := x.Args[0].(*ast.Ident); ok && w.Name == "w" {
					writes = true
				}
			}
		}
		return true
	})
	return refs, writes
}

// localNames are the names code declares for itself (parameters, :=, range
// and var): a use of one is no package func of the same name.
func localNames(n ast.Node) map[string]bool {
	out := map[string]bool{}
	add := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok {
			out[id.Name] = true
		}
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, e := range x.Lhs {
					add(e)
				}
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				add(x.Key)
				add(x.Value)
			}
		case *ast.ValueSpec:
			for _, id := range x.Names {
				add(id)
			}
		case *ast.Field:
			for _, id := range x.Names {
				add(id)
			}
		}
		return true
	})
	return out
}

// importNames are the names a file's imports are used by.
func importNames(f *ast.File) map[string]bool {
	out := map[string]bool{}
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if im.Name != nil {
			name = im.Name.Name
		}
		out[name] = true
	}
	return out
}

func stringLit(e ast.Expr) string {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	s, _ := strconv.Unquote(lit.Value)
	return s
}

// reachesJSON says whether code referring to refs (or writing itself) can
// answer JSON: some func it reaches by name writes JSON. By name, so a
// shared method name counts for every type: a route listed internal that
// never answers JSON is the cost, never a JSON route missed.
func reachesJSON(refs []string, direct bool, graph map[string][]string, writes map[string]bool) bool {
	if direct {
		return true
	}
	seen := map[string]bool{}
	stack := append([]string(nil), refs...)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		if writes[n] {
			return true
		}
		stack = append(stack, graph[n]...)
	}
	return false
}

// muxRoute is one pattern Routes registers, with what its handler
// expression refers to.
type muxRoute struct {
	pattern string
	refs    []string
	direct  bool
}

func muxRoutesFromSource(t *testing.T, src string) []muxRoute {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "routes.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkgs := importNames(f)
	var out []muxRoute
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Routes" || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			if p := stringLit(call.Args[0]); p != "" {
				refs, w := jsonRefs(call.Args[1], pkgs)
				out = append(out, muxRoute{pattern: p, refs: refs, direct: w})
			}
			return true
		})
	}
	return out
}

// jsonRouteGaps checks routes.go's source against a classification: each
// route that can answer JSON needs a key, each key must name such a route
// (the first case that answers it, as the router tries them), and each
// public key needs a shape case.
func jsonRouteGaps(t *testing.T, src string, routes map[string]jsonRoute, shapes map[string]bool) []string {
	t.Helper()
	graph, writes := viewerFuncGraph(t)
	_, cases := routerFromSource(t, src)
	mux := muxRoutesFromSource(t, src)
	rf, err := parser.ParseFile(token.NewFileSet(), "routes.go", src, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	pkgs := importNames(rf)

	jsonCase := map[int]bool{}
	for i, c := range cases {
		refs, w := jsonRefs(&ast.BlockStmt{List: c.body}, pkgs)
		jsonCase[i] = reachesJSON(refs, w, graph, writes)
	}
	jsonMux := map[string]bool{}
	for _, m := range mux {
		if m.pattern != "/p/" && reachesJSON(m.refs, m.direct, graph, writes) {
			jsonMux[m.pattern] = true
		}
	}

	var gaps []string
	classifiedCase := map[int]bool{}
	classifiedMux := map[string]bool{}
	keys := make([]string, 0, len(routes))
	for k := range routes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		r := routes[key]
		if strings.TrimSpace(r.why) == "" {
			gaps = append(gaps, "jsonRoutes "+strconv.Quote(key)+" says no reader (why)")
		}
		if r.public && !shapes[key] {
			gaps = append(gaps, "public JSON route "+strconv.Quote(key)+" has no case in viewerShapeCases")
		}
		method, path, ok := jsonRouteKey(key)
		if !ok {
			gaps = append(gaps, "jsonRoutes key "+strconv.Quote(key)+" is not \"METHOD route\"")
			continue
		}
		if strings.HasPrefix(path, "/") {
			found := ""
			for _, m := range mux {
				if m.pattern != "/p/" && muxCovers(m.pattern, path) && (found == "" || len(m.pattern) > len(found)) {
					found = m.pattern
				}
			}
			switch {
			case found == "":
				gaps = append(gaps, "jsonRoutes "+strconv.Quote(key)+" matches no route")
			case !jsonMux[found]:
				gaps = append(gaps, "jsonRoutes "+strconv.Quote(key)+" names mux pattern "+strconv.Quote(found)+", which answers no JSON: drop it")
			default:
				classifiedMux[found] = true
			}
			continue
		}
		row := invRow{path: path, methods: map[string]bool{method: true}}
		first := -1
		for i, c := range cases {
			if c.matches(row) {
				first = i
				break
			}
		}
		switch {
		case first < 0:
			gaps = append(gaps, "jsonRoutes "+strconv.Quote(key)+" matches no route")
		case !jsonCase[first]:
			gaps = append(gaps, "jsonRoutes "+strconv.Quote(key)+" names the case at "+cases[first].pos+", which answers no JSON: drop it")
		default:
			classifiedCase[first] = true
		}
	}
	for shape := range shapes {
		if r, ok := routes[shape]; !ok || !r.public {
			gaps = append(gaps, "viewerShapeCases has "+strconv.Quote(shape)+", which jsonRoutes doesn't list as public")
		}
	}
	for i, c := range cases {
		if jsonCase[i] && !classifiedCase[i] {
			gaps = append(gaps, "project route case at "+c.pos+" ("+c.String()+") answers JSON and is in neither list")
		}
	}
	for p := range jsonMux {
		if !classifiedMux[p] {
			gaps = append(gaps, "mux pattern "+strconv.Quote(p)+" answers JSON and is in neither list")
		}
	}
	sort.Strings(gaps)
	return gaps
}

// jsonRouteDocGaps compares docs/API/overview.md's JSON routes table with
// the list: the same routes, each with the same class.
func jsonRouteDocGaps(doc string, routes map[string]jsonRoute) []string {
	_, section, _ := strings.Cut(doc, "\n## JSON routes\n")
	section, _, _ = strings.Cut(section, "\n## ")
	rows := map[string]string{}
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 4 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`") {
			continue
		}
		rows[strings.Trim(strings.TrimSpace(cells[1]), "`")] = strings.TrimSpace(cells[2])
	}
	var gaps []string
	if len(rows) == 0 {
		return []string{"docs/API/overview.md has no JSON routes table"}
	}
	for key, r := range routes {
		want := "internal"
		if r.public {
			want = "public"
		}
		switch got, ok := rows[key]; {
		case !ok:
			gaps = append(gaps, "docs/API/overview.md#json-routes has no row for "+strconv.Quote(key))
		case got != want:
			gaps = append(gaps, "docs/API/overview.md#json-routes says "+strconv.Quote(key)+" is "+got+", jsonRoutes "+want)
		}
	}
	for key := range rows {
		if _, ok := routes[key]; !ok {
			gaps = append(gaps, "docs/API/overview.md#json-routes has "+strconv.Quote(key)+", which jsonRoutes doesn't list")
		}
	}
	sort.Strings(gaps)
	return gaps
}

const jsonRoutesHelp = `Each route that answers JSON is classified in jsonRoutes (internal/viewer/json_routes_test.go), keyed "METHOD route" as docs/API/security.md writes it: public (a tool, mod, script or playtest outside the viewer's pages reads its keys; add its case to viewerShapeCases, run go test ./internal/viewer -run TestViewerJSONShapes -update, and add its row to docs/API/overview.md#json-routes) or internal (only the viewer's own JS reads it; say which file). A key whose route is gone, or no longer answers JSON, goes too.`

// TestEveryJSONRouteIsClassified fails when a route of routes.go can answer
// JSON (its case or mux handler reaches, by name, a func that sets
// Content-Type application/json or encodes into w) and jsonRoutes has no key
// for it, when a key names no JSON route, and when a public key has no shape
// case, and when docs/API/overview.md's JSON routes table differs from the
// list.
func TestEveryJSONRouteIsClassified(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(repoPath("docs", "API", "overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	gaps := jsonRouteGaps(t, string(src), jsonRoutes, viewerShapeKeys())
	if gaps = append(gaps, jsonRouteDocGaps(string(doc), jsonRoutes)...); len(gaps) > 0 {
		t.Errorf("%s\n\n%s", strings.Join(gaps, "\n"), jsonRoutesHelp)
	}
}

// A new JSON route in neither list fails the guard, and so does a key left
// behind.
func TestJSONRouteGuardCatchesANewRouteAndAStaleKey(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatal(err)
	}
	const anchor = "\tdefault:\n\t\treturn false"
	if !strings.Contains(string(src), anchor) {
		t.Fatal("routes.go's area switches have no default case to add a route before")
	}
	withRoute := strings.Replace(string(src), anchor,
		"\tcase rest == \"temporary.json\" && r.Method == http.MethodGet:\n\t\ts.handleStatusJSON(w, r, proj, prefix)\n"+anchor, 1)
	gaps := strings.Join(jsonRouteGaps(t, withRoute, jsonRoutes, viewerShapeKeys()), "\n")
	if !strings.Contains(gaps, `(eq "temporary.json" && method "GET") answers JSON and is in neither list`) {
		t.Errorf("a new JSON route went unnoticed:\n%s", gaps)
	}

	stale := map[string]jsonRoute{"GET no-such.json": {why: "x"}, "GET graph": {why: "x"}}
	for k, v := range jsonRoutes {
		stale[k] = v
	}
	gaps = strings.Join(jsonRouteGaps(t, string(src), stale, viewerShapeKeys()), "\n")
	for _, want := range []string{`"GET no-such.json" matches no route`, `"GET graph" names the case at`} {
		if !strings.Contains(gaps, want) {
			t.Errorf("a stale key went unnoticed: want %q in\n%s", want, gaps)
		}
	}

	// A public POST is pinned like a GET: dropping its shape case shows.
	noCase := viewerShapeKeys()
	delete(noCase, "POST issue/<slug>/approve")
	gaps = strings.Join(jsonRouteGaps(t, string(src), jsonRoutes, noCase), "\n")
	if want := `public JSON route "POST issue/<slug>/approve" has no case in viewerShapeCases`; !strings.Contains(gaps, want) {
		t.Errorf("a public POST without a shape case went unnoticed: want %q in\n%s", want, gaps)
	}

	// The doc's table and the list can't drift: a route the doc lacks, a
	// row the list lacks and a class that differs each show.
	doc := "x\n## JSON routes\n\n| Route | Class | Read by |\n|:--|:--|:--|\n| `GET a.json` | internal | x |\n| `GET b.json` | internal | x |\n\n## Next\n| `GET c.json` | public | x |\n"
	got := strings.Join(jsonRouteDocGaps(doc, map[string]jsonRoute{"GET a.json": {public: true}, "GET c.json": {}}), "\n")
	for _, want := range []string{`says "GET a.json" is internal, jsonRoutes public`, `has "GET b.json", which jsonRoutes doesn't list`, `has no row for "GET c.json"`} {
		if !strings.Contains(got, want) {
			t.Errorf("a drift between doc and list went unnoticed: want %q in\n%s", want, got)
		}
	}
}
