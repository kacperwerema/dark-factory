package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// TestAReloadRacingThePagesOwnReloadStillLoads: the session's reload lands
// while the page reloads itself, as the Status page does when main goes
// green (ci-red-log/TP2, 2026-11-30). Before the fix about one reload in five
// here failed with "Not attached to an active page" or net::ERR_ABORTED; the
// runner now loads it again. TestALoadThePageItselfInterruptedLoadsAgain
// pins the rule without Chrome.
func TestAReloadRacingThePagesOwnReloadStillLoads(t *testing.T) {
	needChrome(t)
	b, err := NewBrowser(false, 1440, 900)
	if err != nil {
		t.Skip("no Chrome:", err)
	}
	t.Cleanup(b.Close)
	// ?go replaces itself with ?done a moment after it loads.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>race</title><p>race</p><script>if (location.search === '?go') setTimeout(function () { location.replace(location.pathname + '?done'); }, 30);</script>`)
	}))
	t.Cleanup(srv.Close)
	pg, err := b.NewPage(&Viewport{W: 1440, H: 900})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pg.Close)
	var log bytes.Buffer
	e := &stepEnv{sc: &Scenario{Base: srv.URL, Spec: &ScenarioSpec{}}, page: pg, snaps: map[string]string{}, log: &log}
	open := Action{Kind: "open", Arg: &yaml.Node{Kind: yaml.ScalarNode, Value: "/?go"}, Line: 1}
	reload := Action{Kind: "reload", Line: 2}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	for i := range 30 {
		if err := e.do(ctx, open); err != nil {
			t.Fatalf("try %d: open: %v", i, err)
		}
		// Into the page's own navigation: it starts 30 ms after the load.
		time.Sleep(time.Duration(20+i%20) * time.Millisecond)
		if err := e.do(ctx, reload); err != nil {
			t.Fatalf("try %d: reload raced the page's own reload: %v", i, err)
		}
	}
}
