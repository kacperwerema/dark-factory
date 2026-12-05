package viewer

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/timing"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// coldTranscripts and coldTranscriptTurns size the transcripts the cold
// company page reads: 64 sessions of about 1.5 MB, hard links to one file,
// so the fixture is cheap to write and dear to read.
const (
	coldTranscripts     = 64
	coldTranscriptTurns = 60
)

// coldTranscript is one session as Claude Code writes it: the bytes are
// mostly tool results (user records) and little of it is usage.
func coldTranscript(lead string, at time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"agent-name","agentName":%q,"sessionId":"s"}`+"\n", lead)
	result, _ := json.Marshal(strings.Repeat("func main() {\n\tfmt.Println(\"a line of a file an agent read\")\n}\n", 350))
	for i := 0; i < coldTranscriptTurns; i++ {
		ts := at.Add(time.Duration(i) * time.Second).UTC().Format(time.RFC3339Nano)
		fmt.Fprintf(&b, `{"type":"assistant","sessionId":"s","timestamp":%q,"message":{"id":"msg_%d","model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/x.go"}}]}}`+"\n", ts, i)
		fmt.Fprintf(&b, `{"type":"user","sessionId":"s","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","content":%s}]},"toolUseResult":{"stdout":""}}`+"\n", ts, result)
	}
	return b.String()
}

// withColdTranscripts gives proj coldTranscripts sessions in its project
// folder and returns their paths.
func withColdTranscripts(t *testing.T, proj tracker.Project) []string {
	t.Helper()
	dir := t.TempDir()
	orig := spendProjectsDir
	spendProjectsDir = func() string { return dir }
	t.Cleanup(func() { spendProjectsDir = orig; spend.ResetCache() })
	folder := bench.TranscriptFolders(dir, proj.Root())
	if len(folder) == 0 {
		// A long temp path: the folder must exist for the glob to find it.
		slug := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(proj.Root(), "-")
		folder = []string{filepath.Join(dir, slug)}
	}
	if err := os.MkdirAll(folder[0], 0o755); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(folder[0], "s00.jsonl")
	writeFile(t, first, coldTranscript(tracker.LeadSessionName(&proj), time.Now().Add(-time.Hour)))
	paths := []string{first}
	for i := 1; i < coldTranscripts; i++ {
		p := filepath.Join(folder[0], fmt.Sprintf("s%02d.jsonl", i))
		if err := os.Link(first, p); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

// decodeEveryLine is the cheapest honest reading of the transcripts that
// decodes each line, one file after another: the first company page after a
// restart did this and a second pass over each file, and took 4 s.
func decodeEveryLine(t *testing.T, paths []string) {
	t.Helper()
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			var line struct {
				Type    string `json:"type"`
				Message struct {
					ID string `json:"id"`
				} `json:"message"`
			}
			if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
				t.Fatal(err)
			}
		}
		f.Close()
	}
}

// companyColdCheck: the cold page takes at most companyColdShare of one
// serial decode of the same transcripts (the code before took more than
// all of it), or under Limit on a machine where that is quick.
const companyColdShare = 0.6

var companyColdCheck = timing.Check{Limit: 50 * time.Millisecond, Ratio: companyColdShare}

// TestCompanyPageColdTranscripts: the first company page after a viewer
// restart reads every transcript of the weeks shown. It decodes only the
// records it counts and reads several files at once, so it takes a part of
// the time of decoding them all in turn.
func TestCompanyPageColdTranscripts(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: reads about 100 MB of transcripts several times")
	}
	withMockTmuxSessions(t, nil)
	proj := scenarioProject(t, "company-scale")
	paths := withColdTranscripts(t, proj)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	// The issues, templates and git readings are warm: what is timed is the
	// transcripts, dropped before each load as a restart drops them.
	body, _ := timedGet(t, ts.URL+"/p/acme/company")
	if !strings.Contains(body, "floor.plan") {
		t.Fatal("not the company page")
	}
	op := func() time.Duration {
		spend.ResetCache()
		_, d := timedGet(t, ts.URL+"/p/acme/company")
		return d
	}
	base := timing.Timed(func() { decodeEveryLine(t, paths) })
	r := companyColdCheck.Run(op, base).SkipSaturated(t)
	if r.Slow {
		t.Errorf("cold company page: %s (baseline: decoding every line in turn)", r)
	}
	t.Logf("%d transcripts: cold %s", coldTranscripts, r)
	// The links repeat one session's message ids: each counts once.
	if got, want := companySpend(&proj, nil, time.Now()).Find(spend.HQ).Total().Tokens(), int64(15*coldTranscriptTurns); got != want {
		t.Errorf("HQ spent %d tokens, the transcripts hold %d", got, want)
	}
}
