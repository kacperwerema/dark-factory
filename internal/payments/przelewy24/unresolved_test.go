package przelewy24

import (
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// renewalTx is the renewal charge's transaction at the stub (the one that
// asked for card notifications).
func (k *kit) renewalTx() *tx {
	k.t.Helper()
	k.s.mu.Lock()
	defer k.s.mu.Unlock()
	for _, x := range k.s.txs {
		if x.urlCard != "" {
			return x
		}
	}
	k.t.Fatal("no renewal charge at P24")
	return nil
}

// unresolved is a card subscription whose first renewal P24 took and never
// answered, 4 days after it was sent.
func unresolved(t *testing.T) (*kit, payments.Checkout) {
	k, co := subscribed(t)
	k.s.charge = "silent"
	k.c.add(31 * 24 * time.Hour)
	k.tick()
	for range 8 {
		k.c.add(12 * time.Hour)
		k.tick()
	}
	s := k.sub(co)
	if got := k.app.types(); got != "payment.paid subscription.unresolved" || s.State != payments.SubscriptionPastDue || s.UnresolvedSince == nil || s.NextChargeAt != nil {
		t.Fatalf("day 4: the app got %q; %s, unresolved since %v, next %v", got, s.State, s.UnresolvedSince, s.NextChargeAt)
	}
	return k, co
}

// TestUnresolvedRenewal: a renewal charge P24 was sent and still shows as
// unpaid is never followed by a second charge for the same period; only P24
// ends the wait.
func TestUnresolvedRenewal(t *testing.T) {
	t.Run("unresolved past 72 hours makes no second charge", func(t *testing.T) {
		k, co := unresolved(t)
		k.app.mu.Lock()
		ev := k.app.events[1]
		k.app.mu.Unlock()
		if ev.Payment == nil || ev.Payment.State != payments.PaymentPending || ev.Payment.ChargeKey != co.SubscriptionID+"/1/1" || ev.Subscription.GraceUntil == nil {
			t.Errorf("subscription.unresolved: %+v %+v", ev.Payment, ev.Subscription)
		}
		for range 16 { // to day 12, past the retries and the grace
			k.c.add(12 * time.Hour)
			k.tick()
		}
		if n := k.s.count("/card/charge"); n != 1 {
			t.Errorf("%d card/charge calls, want 1", n)
		}
		s := k.sub(co)
		if got := k.app.types(); got != "payment.paid subscription.unresolved subscription.unpaid" || s.EndReason != payments.EndPaymentUnresolved {
			t.Errorf("the app got %q; end reason %q", got, s.EndReason)
		}
	})
	t.Run("a late paid settles once", func(t *testing.T) {
		k, co := unresolved(t)
		x := k.renewalTx()
		k.s.mu.Lock()
		k.s.take(x, 218)
		note := k.s.note(x, x.amount, x.amount)
		k.s.mu.Unlock()
		for range 2 {
			if code := k.post(note); code != 200 {
				t.Fatalf("late notification: %d", code)
			}
		}
		k.tick()
		k.c.add(12 * time.Hour)
		k.tick()
		s := k.sub(co)
		if got := k.app.types(); got != "payment.paid subscription.unresolved subscription.renewed" {
			t.Errorf("the app got %q", got)
		}
		if s.State != payments.SubscriptionActive || s.UnresolvedSince != nil || s.GraceUntil != nil || k.s.count("/card/charge") != 1 {
			t.Errorf("%s, unresolved since %v, grace %v, %d charges", s.State, s.UnresolvedSince, s.GraceUntil, k.s.count("/card/charge"))
		}
	})
	for name, end := range map[string]func(k *kit, x *tx){
		"a confirmed failure retries": func(k *kit, x *tx) {
			k.s.mu.Lock()
			note := k.s.cardNote(x, "card_declined")
			k.s.mu.Unlock()
			if code := k.post(note); code != 200 {
				k.t.Fatalf("card notification: %d", code)
			}
		},
		"returned at P24 ends the wait": func(k *kit, x *tx) {
			k.s.mu.Lock()
			x.status = 3
			k.s.mu.Unlock()
		},
	} {
		t.Run(name, func(t *testing.T) {
			k, co := unresolved(t)
			end(k, k.renewalTx())
			k.s.charge = "" // the retry is paid
			k.c.add(time.Hour)
			k.tick()
			s := k.sub(co)
			if s.State != payments.SubscriptionPastDue || s.UnresolvedSince != nil || s.NextChargeAt == nil {
				t.Fatalf("after the failure: %s, unresolved since %v, next %v; the app got %q", s.State, s.UnresolvedSince, s.NextChargeAt, k.app.types())
			}
			k.c.add(24 * time.Hour) // day 3 had passed: the retry waits one day
			k.tick()
			k.tick()
			if got := k.app.types(); got != "payment.paid subscription.unresolved subscription.past_due subscription.renewed" || k.s.count("/card/charge") != 2 || k.sub(co).State != payments.SubscriptionActive {
				t.Errorf("the app got %q, %d card/charge calls, %s", got, k.s.count("/card/charge"), k.sub(co).State)
			}
		})
	}
}
