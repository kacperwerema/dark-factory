package spend

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

// Two loads at once (a page and the stats warm-up after a viewer restart)
// read a transcript once and give the same records, in file order.
func TestConcurrentLoadsReadAFileOnce(t *testing.T) {
	ResetCache()
	t.Cleanup(ResetCache)
	dir := t.TempDir()
	at := time.Now().Add(-time.Minute).UTC()
	for i := range 20 {
		line := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m%d","model":"x","usage":{"input_tokens":%d,"output_tokens":1}}}`+"\n", at.Format(time.RFC3339Nano), i, i)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("s%02d.jsonl", i)), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "s00.jsonl")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	reads := make([]*fileRead, 16)
	lists := make([][]session, 4)
	for i := range reads {
		wg.Add(1)
		go func() { defer wg.Done(); reads[i] = readFile(path, st) }()
	}
	for i := range lists {
		wg.Add(1)
		go func() { defer wg.Done(); lists[i], _ = folderRecords(dir, at.Add(-time.Hour), true) }()
	}
	wg.Wait()
	for _, r := range reads {
		if r != reads[0] {
			t.Fatal("two reads of one unchanged file: it was parsed twice")
		}
	}
	if len(lists[0]) != 20 {
		t.Fatalf("%d sessions, want 20", len(lists[0]))
	}
	for i, s := range lists[0] {
		if len(s.recs) != 1 || s.recs[0].id != fmt.Sprintf("m%d", i) {
			t.Fatalf("session %d: %+v, want message m%d", i, s.recs, i)
		}
	}
	for _, l := range lists[1:] {
		if !reflect.DeepEqual(l, lists[0]) {
			t.Error("two loads at once differ")
		}
	}
	if len(reading) != 0 || len(readSlots) != 0 {
		t.Errorf("left behind: %d reads under way, %d slots taken", len(reading), len(readSlots))
	}
}
