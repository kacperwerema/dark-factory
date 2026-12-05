package jsonfile_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// A jsonfile.Write call site is "<file> <func> <path argument>": the file
// from the repo root, the enclosing func (Type.Method for a method) and the
// first argument's source. A call site is in exactly one of the two lists
// below (report o-20261129-a1a5, proposal 5).

// sharedStateWrites are the writes of a shared state file: one another
// process, another issue-cli build or the next release reads, so its keys are
// pinned (testdata/state-shapes) and a sample from the last release must
// still load (testdata/state-samples). The value is its stateFiles name.
var sharedStateWrites = map[string]string{
	"internal/viewerstate/viewerstate.go Write path":                                                     "viewer",
	"internal/tracker/data.go SaveData path":                                                             "issue-data",
	"internal/tracker/stats.go SaveStats path":                                                           "issue-stats",
	"internal/ci/state.go WriteState StatePath(root)":                                                    "ci-state",
	"internal/ci/state.go writeRun filepath.Join(RunsDir(root), runName(run.Sha, run.Tier) + \".json\")": "ci-run",
	"internal/health/health.go Write path":                                                               "health-snapshot",
	"internal/health/opinion.go SaveOpinion path":                                                        "health-opinion",
}

// internalStateWrites are outside the 1.x freeze, each with why: the binary
// that writes the file is the one that reads it, or it is rebuilt when lost.
var internalStateWrites = map[string]string{
	// Rows 36-43 of the report.
	"internal/autostart/autostart.go Save Path(root, project)":                                     "auto-start state, read by the viewer and issue-cli autostart of the same install",
	"internal/autostart/budget.go WithShare lastPath(dir)":                                         "auto-start's last start, same install",
	"internal/autostart/budget.go WithShare sharePath(dir)":                                        "auto-start's share, same install",
	"internal/postmortem/defaults.go SetAfter path":                                                ".postmortem-defaults/<project>.json, the viewer's and issue-cli's of one install",
	"internal/agentrun/idle.go writeIdle path":                                                     ".agent-logs/<session>/idle.json, one session's, gone with it",
	"internal/leadstate/leadstate.go Store.Save p":                                                 "leadstate/<lead>.json, the lead's own, read by agentrun and the crew pages",
	"internal/viewer/owner_store.go ownerAuth.saveLocked o.file":                                   "owner/sessions.json: secret-bearing (0600), the viewer's own; no test reads the real file, a shape test would use a fixture",
	"internal/connectors/run.go writeState filepath.Join(dir, \"state.json\")":                     "connectors/<dept>/state.json, the connectors page's",
	"internal/connectors/listing.go SaveAnswer path":                                               "connectors/<dept>/listing.json, the connectors page's",
	"internal/payments/przelewy24/state.go state.save filepath.Join(s.dir, r.Session + \".json\")": "payments kit, a separate product outside the viewer freeze",
	"internal/payments/invoice.go RecordInvoice.Issue path":                                        "payments kit, a separate product outside the viewer freeze",
	"internal/payments/renewals.go Renewals.save r.path(rec.ID)":                                   "payments kit, a separate product outside the viewer freeze",
	"internal/payments/consent.go ConsentFlow.writeFile path":                                      "payments kit, a separate product outside the viewer freeze",
	"internal/bench/record.go Save filepath.Join(dir, \"run.json\")":                               "bench run.json, read by issue-cli bench and experiment of the same build",
	"internal/bench/record.go Save filepath.Join(dir, \"holdout.json\")":                           "bench holdout.json, same build",
	"internal/bench/smoke.go SaveSmoke SmokePath()":                                                "bench smoke.json, same build",
	"internal/tracker/decision_drift.go SaveDriftMark DriftMarkPath(issueDir)":                     "decision_drift.json, a marker issue-cli rewrites",
	// Not in the report's table: each is one install's own.
	"cmd/playtest/serve.go writeRecord recordPath(repo, r.Scenario)":          "playtest serve's record of a sandbox it started",
	"cmd/issue-cli/cmd_reel.go reelQA reel.ReportPath(mp4)":                   "a reel's render report beside its mp4",
	"cmd/issue-cli/cmd_lead_tick_observe.go leadObserveOnce path":             "the lead tick's own observation cache",
	"cmd/issue-cli/cmd_lead_tick.go leadTickOnce path":                        "the lead tick's own state",
	"cmd/issue-cli/cmd_cms.go writeCmsState filepath.Join(dir, cmsStateFile)": "the cms command's own state",
	"internal/goals/jobfile.go WriteMetrics path":                             "a goal job's metrics file, rewritten each run",
	"internal/reel/render.go Render res.PlanFile":                             "a reel's render plan, rebuilt each render",
	"internal/ci/results.go parseResult list":                                 "<kind>.tests.json (row 32): the per-test list of one run, read by the same build",
	"internal/deploy/deploy.go save filepath.Join(dir, rec.ID + \".json\")":   "a deploy record, read by issue-cli deploy of the same install",
	"internal/testshard/listing.go WriteListing path":                         "the test shard listing cache, rebuilt when lost",
	"internal/clean/state.go write path":                                      "issue-cli clean's own state",
	"internal/queue/queue.go save Path(issueDir)":                             "the lead's queue, viewer and issue-cli of one install",
	"internal/cpuload/held.go AddHeld path":                                   "CPU-load holds, a cache",
	"internal/leaks/longlived.go RecordMem path":                              "leak-check memory readings, a cache",
	"internal/telemetry/share/settings.go Save p":                             "telemetry share settings of one install",
	"internal/routing/state.go update statePath(dir)":                         "routing's own state",
	"internal/jobs/jobs.go saveState StatePath(root, project)":                "scheduled jobs' state, viewer and issue-cli of one install",
	"internal/yolo/yolo.go Save Path(root, project)":                          "YOLO state, viewer and issue-cli of one install",
	"internal/fseventsd/fseventsd.go Append path":                             "fseventsd readings, a cache",
	"internal/diskuse/diskuse.go Append path":                                 "disk-use readings, a cache",
}

// TestEveryStateFileIsClassified finds every jsonfile.Write call in cmd/ and
// internal/ (tests aside) and fails when one is in neither sharedStateWrites
// nor internalStateWrites, in both, or a listed one is gone. A shared write
// names a stateFiles entry, and every entry is written by a listed call or
// says who writes it.
func TestEveryStateFileIsClassified(t *testing.T) {
	// The guard bites: a new call in a file it scans is reported.
	if got := classify(writeSites(t, "x/y.go", `package y
import "github.com/kacperwerema/dark-factory/internal/jsonfile"
func Save(p string) error { return jsonfile.Write(p, 1, 0o600) }`), nil, nil); len(got) != 1 || !strings.Contains(got[0], "x/y.go Save p") {
		t.Fatalf("a new jsonfile.Write call gave %q", got)
	}

	root := filepath.Join("..", "..")
	var sites []string
	var scanned int
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(filepath.Dir(path)) == "jsonfile" {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			scanned++
			sites = append(sites, writeSites(t, filepath.ToSlash(rel), string(src))...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if scanned < 100 {
		t.Fatalf("scanned only %d files: the walk is broken", scanned)
	}
	for _, msg := range classify(sites, sharedStateWrites, internalStateWrites) {
		t.Error(msg)
	}

	names := map[string]stateFile{}
	for _, c := range stateFiles {
		names[c.name] = c
	}
	written := map[string]bool{}
	for site, name := range sharedStateWrites {
		if _, ok := names[name]; !ok {
			t.Errorf("sharedStateWrites[%q] names %q, which is no stateFiles entry", site, name)
		}
		written[name] = true
	}
	for _, c := range stateFiles {
		if !written[c.name] && c.writer == "" {
			t.Errorf("stateFiles entry %s has no write in sharedStateWrites and no writer", c.name)
		}
	}
}

// classify is the guard's verdict on the call sites found.
func classify(sites []string, shared, internal map[string]string) []string {
	var out []string
	found := map[string]bool{}
	for _, s := range sites {
		found[s] = true
		_, isShared := shared[s]
		_, isInternal := internal[s]
		switch {
		case isShared && isInternal:
			out = append(out, "jsonfile.Write at "+s+" is in both sharedStateWrites and internalStateWrites: keep one")
		case !isShared && !isInternal:
			out = append(out, "jsonfile.Write at "+s+" is unclassified: add it to sharedStateWrites (another process, build or release reads the file: give it a stateFiles entry, a shape file and a sample) or to internalStateWrites with why (internal/jsonfile/statefiles_guard_test.go)")
		}
	}
	for _, list := range []map[string]string{shared, internal} {
		for s := range list {
			if !found[s] {
				out = append(out, "a listed jsonfile.Write at "+s+" is gone: drop or update its line")
			}
		}
	}
	sort.Strings(out)
	return out
}

// writeSites lists the jsonfile.Write calls in one file. A jsonfile.Write
// that is not called (passed as a value) is reported as its own site, so it
// can't hide a write.
func writeSites(t *testing.T, rel, src string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	local := ""
	for _, imp := range f.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == "github.com/kacperwerema/dark-factory/internal/jsonfile" {
			local = "jsonfile"
			if imp.Name != nil {
				local = imp.Name.Name
			}
		}
	}
	if local == "" {
		return nil
	}
	isWrite := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Write" {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Name == local
	}
	var out []string
	for _, d := range f.Decls {
		owner := "var"
		if fn, ok := d.(*ast.FuncDecl); ok {
			owner = fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				owner = recvName(fn.Recv.List[0].Type) + "." + owner
			}
		}
		called := map[ast.Expr]bool{}
		ast.Inspect(d, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && isWrite(call.Fun) {
				called[call.Fun] = true
				arg := "?"
				if len(call.Args) > 0 {
					arg = types.ExprString(call.Args[0])
				}
				out = append(out, rel+" "+owner+" "+arg)
			}
			return true
		})
		ast.Inspect(d, func(n ast.Node) bool {
			if e, ok := n.(ast.Expr); ok && isWrite(e) && !called[e] {
				out = append(out, rel+" "+owner+" (jsonfile.Write as a value at "+fset.Position(e.Pos()).String()+": call it directly)")
			}
			return true
		})
	}
	return out
}

func recvName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return recvName(x.X)
	case *ast.IndexExpr:
		return recvName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return types.ExprString(e)
}
