package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestOpenWaitsOutASuspendedNetwork: a page load Chrome fails because the
// machine's network was suspended (lead-agents/TP10 in local CI at 04:14 on
// 2026-11-19) is loaded again until it loads; any other load error fails the
// open at once.
func TestOpenWaitsOutASuspendedNetwork(t *testing.T) {
	suspended := errors.New("page load error net::ERR_NETWORK_IO_SUSPENDED")
	calls := 0
	err := navigate(context.Background(), time.Minute, func() error {
		calls++
		if calls < 3 {
			return suspended
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("suspended twice then loaded: err %v after %d loads, want nil after 3", err, calls)
	}

	calls = 0
	other := errors.New("page load error net::ERR_CONNECTION_REFUSED")
	if err := navigate(context.Background(), time.Minute, func() error { calls++; return other }); !errors.Is(err, other) || calls != 1 {
		t.Errorf("a refused connection: err %v after %d loads, want it after 1", err, calls)
	}

	calls = 0
	if err := navigate(context.Background(), 0, func() error { calls++; return suspended }); !errors.Is(err, suspended) || calls != 2 {
		t.Errorf("still suspended past the budget: err %v after %d loads, want it after 2 (one load after the budget)", err, calls)
	}
}

// TestALoadThePageItselfInterruptedLoadsAgain: the Status page reloads
// itself when main goes green, and the session's reload raced it
// (ci-red-log/TP2 in local CI at 330af38, 2026-11-30): Chrome answered
// "Not attached to an active page" or net::ERR_ABORTED. Such a load is made
// again; past the budget the step fails with the runner's own message.
func TestALoadThePageItselfInterruptedLoadsAgain(t *testing.T) {
	for _, msg := range []string{"Not attached to an active page (-32000)", "page load error net::ERR_ABORTED"} {
		raced := errors.New(msg)
		calls := 0
		err := navigate(context.Background(), time.Minute, func() error {
			calls++
			if calls < 3 {
				return raced
			}
			return nil
		})
		if err != nil || calls != 3 {
			t.Errorf("%s twice then loaded: err %v after %d loads, want nil after 3", msg, err, calls)
		}

		calls = 0
		err = navigate(context.Background(), 0, func() error { calls++; return raced })
		if err == nil || calls != 2 || !strings.Contains(err.Error(), "the page kept navigating on its own") || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s past the budget: err %v after %d loads, want the runner's own message naming it after 2", msg, err, calls)
		}
	}
}
