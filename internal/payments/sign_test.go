package payments

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func signedEvent(t *testing.T, secret []byte, id string, at time.Time) ([]byte, string) {
	t.Helper()
	body, err := json.Marshal(Event{ID: id, Type: EventPaymentPaid, Provider: "standin", Occurred: at})
	if err != nil {
		t.Fatal(err)
	}
	return body, Sign(secret, at, body)
}

// A captured delivery replayed one minute later is inside the 5-minute
// window, so the timestamp check alone lets it through (report
// o-20261125-169a, C9); the Verifier refuses it by its event id.
func TestVerifierRefusesAReplayInsideTheWindow(t *testing.T) {
	secret := []byte("events-secret")
	t0 := time.Unix(1_800_000_000, 0)
	body, header := signedEvent(t, secret, "evt_1", t0)
	v := NewVerifier(secret)

	if err := v.Verify(header, body, t0); err != nil {
		t.Fatalf("first delivery: %v", err)
	}
	if err := Verify(secret, header, body, t0.Add(time.Minute)); err != nil {
		t.Fatalf("the stateless check should still pass a replay inside the window: %v", err)
	}
	err := v.Verify(header, body, t0.Add(time.Minute))
	if !errors.Is(err, ErrReplay) || !errors.Is(err, ErrSignature) {
		t.Fatalf("replay after 1m: want ErrReplay (an ErrSignature), got %v", err)
	}

	// The kit's retry after a non-2xx signs the same event afresh: it passes.
	retry := Sign(secret, t0.Add(2*time.Minute), body)
	if err := v.Verify(retry, body, t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("the kit's retry with a fresh signature: %v", err)
	}
	if err := v.Verify(retry, body, t0.Add(3*time.Minute)); !errors.Is(err, ErrReplay) {
		t.Fatalf("a replay of the retry: want ErrReplay, got %v", err)
	}

	// Another event signed in the same second is not a replay.
	other, oh := signedEvent(t, secret, "evt_2", t0)
	if err := v.Verify(oh, other, t0.Add(time.Minute)); err != nil {
		t.Fatalf("another event: %v", err)
	}
	// A bad signature is refused and not remembered.
	if err := v.Verify(header, []byte(`{"id":"evt_3","provider":"standin"}`), t0); !errors.Is(err, ErrSignature) || errors.Is(err, ErrReplay) {
		t.Fatalf("tampered body: want ErrSignature, not ErrReplay, got %v", err)
	}
}

// The id comes from the signed body: an attacker can't dodge the store by
// changing the unsigned Payments-Kit-Event-Id header, and a body without an
// id can't be remembered, so it is refused.
func TestVerifierKeysOnTheSignedBody(t *testing.T) {
	secret := []byte("events-secret")
	t0 := time.Unix(1_800_000_000, 0)
	noID := []byte(`{"type":"payment.paid","provider":"standin"}`)
	if err := NewVerifier(secret).Verify(Sign(secret, t0, noID), noID, t0); !errors.Is(err, ErrSignature) {
		t.Fatalf("a body without an id: want ErrSignature, got %v", err)
	}
	notJSON := []byte(`not json`)
	if err := NewVerifier(secret).Verify(Sign(secret, t0, notJSON), notJSON, t0); !errors.Is(err, ErrSignature) {
		t.Fatalf("a body that is not an event: want ErrSignature, got %v", err)
	}
}

// The store forgets what the window would refuse anyway, and when full of
// live entries it refuses rather than forgets one (a forgotten entry would
// let its replay through); the kit retries a refused delivery.
func TestVerifierStoreIsBoundedByTheWindow(t *testing.T) {
	secret := []byte("events-secret")
	t0 := time.Unix(1_800_000_000, 0)
	v := NewVerifier(secret)
	v.max = 3
	for i := range 3 {
		body, h := signedEvent(t, secret, fmt.Sprintf("evt_%d", i), t0)
		if err := v.Verify(h, body, t0); err != nil {
			t.Fatal(err)
		}
	}
	body, h := signedEvent(t, secret, "evt_full", t0)
	if err := v.Verify(h, body, t0); !errors.Is(err, ErrSignature) || errors.Is(err, ErrReplay) {
		t.Fatalf("full of live entries: want a refusal, got %v", err)
	}
	later := t0.Add(Tolerance + time.Second)
	body, h = signedEvent(t, secret, "evt_later", later)
	if err := v.Verify(h, body, later); err != nil {
		t.Fatalf("after the window the old entries are gone: %v", err)
	}
	if n := v.size(); n != 1 {
		t.Fatalf("store holds %d entries, want 1", n)
	}
}

// Two copies of one delivery at once: exactly one passes.
func TestVerifierConcurrentReplay(t *testing.T) {
	secret := []byte("events-secret")
	t0 := time.Unix(1_800_000_000, 0)
	body, h := signedEvent(t, secret, "evt_1", t0)
	v := NewVerifier(secret)
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed := 0
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v.Verify(h, body, t0) == nil {
				mu.Lock()
				passed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if passed != 1 {
		t.Fatalf("%d of 10 copies passed, want 1", passed)
	}
}
