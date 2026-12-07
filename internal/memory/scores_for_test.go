package memory

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// ScoresFor reads the traces once for both stores (a transition read them
// once per store) and scores the same as Store.Scores store by store; a
// store that can't be read scores nothing and leaves the other's.
func TestScoresForReadsTracesOnce(t *testing.T) {
	issueDir := t.TempDir()
	proj := ProjectStore(issueDir)
	machine := Store{Path: filepath.Join(t.TempDir(), "events.jsonl"), Machine: true}
	var first, second []Outcome
	for h := 0; h < 2*UsefulMin; h += 2 {
		first = append(first, visit("ui/a", "in design", h, boolp(h%4 == 0)))
		second = append(second, visit("ui/b", "testing", h, boolp(true)))
	}
	writeTrace(t, issueDir, "ui/a", first)
	writeTrace(t, issueDir, "ui/b", second)
	for i, o := range first {
		if err := proj.RecordUse([]string{"m-1"}, "agent-a", "ui/a", "in design", o.From.Add(time.Minute)); err != nil {
			t.Fatal(i, err)
		}
	}
	for i, o := range second {
		if err := machine.RecordUse([]string{"s-1"}, "agent-b", "ui/b", "testing", o.From.Add(time.Minute)); err != nil {
			t.Fatal(i, err)
		}
	}

	want := Scores{}
	for _, st := range []Store{proj, machine} {
		sc, err := st.Scores(issueDir)
		if err != nil {
			t.Fatal(err)
		}
		for id, u := range sc {
			want[id] = u
		}
	}
	if want["m-1"].Injections == 0 || want["s-1"].Injections == 0 {
		t.Fatalf("fixture scores nothing: %+v", want)
	}

	before := OutcomeReads()
	got := ScoresFor(issueDir, proj, machine)
	if n := OutcomeReads() - before; n != 1 {
		t.Fatalf("ScoresFor read the traces %d times for two stores, want 1", n)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ScoresFor = %+v\nwant (Store.Scores per store) %+v", got, want)
	}

	broken := Store{Path: t.TempDir()} // a folder: its events can't be read
	if got := ScoresFor(issueDir, broken, proj); !reflect.DeepEqual(got, Scores{"m-1": want["m-1"]}) {
		t.Fatalf("with an unreadable store: %+v", got)
	}
}
