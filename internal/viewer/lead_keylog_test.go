package viewer

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// readKeyLog reads the key log's entries.
func readKeyLog(t *testing.T) []LeadKeyEntry {
	t.Helper()
	f, err := os.Open(LeadKeyLogPath())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []LeadKeyEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e LeadKeyEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("%q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

// Every lead-chat key press is logged with its time, key, target and how it
// went, refused ones too, and so is each message (its size, not its text);
// the log is a file, so a viewer started after this one adds to it.
func TestLeadChatKeysAreLogged(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	proj := setupAgentsProject(t)
	stubLeadChat(t, true)
	leadChatCtrlCMu.Lock()
	leadChatLastCtrlC = map[string]time.Time{}
	leadChatCtrlCMu.Unlock()
	before := time.Now().Add(-time.Second)

	ts := newTestServer(t, []tracker.Project{proj})
	for _, key := range []string{"Escape", "CtrlC", "CtrlC"} {
		leadChatPost(t, ts.URL+"/p/agents/lead/key", "application/json", `{"key":"`+key+`"}`)
	}
	leadChatPost(t, ts.URL+"/p/agents/lead/send", "application/json", `{"text":"1. Tak"}`)
	ts.Close()

	// A restarted viewer keeps the log and adds to it.
	ts = newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	leadChatPost(t, ts.URL+"/p/agents/lead/key", "application/json", `{"key":"Enter"}`)

	var got []string
	for _, e := range readKeyLog(t) {
		if e.At.Before(before) || e.Project != "agents" || e.Target != "=lead-agents:" {
			t.Errorf("entry %+v", e)
		}
		got = append(got, e.Key+" "+e.Result)
	}
	want := "Escape sent, CtrlC sent, CtrlC too-soon, message sent, Enter sent"
	if strings.Join(got, ", ") != want {
		t.Errorf("logged %q, want %q", strings.Join(got, ", "), want)
	}
	data, _ := os.ReadFile(LeadKeyLogPath())
	if strings.Contains(string(data), "Tak") {
		t.Error("a message's text is in the key log")
	}
}

// A log past its cap moves aside to .1 and a new one starts.
func TestLeadKeyLogRotates(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	orig := leadKeyLogMax
	leadKeyLogMax = 10
	t.Cleanup(func() { leadKeyLogMax = orig })
	logLeadKey(LeadKeyEntry{Key: "Escape", Result: "sent"})
	logLeadKey(LeadKeyEntry{Key: "Enter", Result: "sent"})
	if es := readKeyLog(t); len(es) != 1 || es[0].Key != "Enter" {
		t.Fatalf("new log %+v", es)
	}
	if _, err := os.Stat(LeadKeyLogPath() + ".1"); err != nil {
		t.Fatal(err)
	}
}
