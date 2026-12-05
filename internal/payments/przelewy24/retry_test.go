package przelewy24

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// TestKeyOfADeadCheckout: a key whose checkout can't be paid any more opens a
// new session; one still open comes back as it is.
func TestKeyOfADeadCheckout(t *testing.T) {
	ctx := context.Background()
	q := order("order-1", 4999)
	q.IdempotencyKey = "k-1"
	for name, c := range map[string]struct {
		after time.Duration
		poll  bool // the kit's tick marks it failed
		fresh bool
	}{
		"just before expiry": {30*time.Minute - time.Second, false, false},
		"at expiry":          {30 * time.Minute, false, true},
		"expired":            {31 * time.Minute, false, true},
		"failed":             {41 * time.Minute, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, "https://kit.example/hook")
			co := r.checkout(q)
			r.c.add(c.after)
			if c.poll {
				if evs := r.pending(); len(evs) != 1 || evs[0].Type != payments.EventPaymentFailed {
					t.Fatalf("pending: %v", evs)
				}
			}
			again := r.checkout(q)
			if fresh := again.ID != co.ID; fresh != c.fresh {
				t.Fatalf("a new session: %v, want %v", fresh, c.fresh)
			}
			if !c.fresh {
				return
			}
			if again.URL == co.URL || !again.ExpiresAt.Equal(r.c.Now().Add(30*time.Minute)) {
				t.Errorf("the new one: %+v", again)
			}
			r.restart()
			if third := r.checkout(q); third.ID != again.ID {
				t.Errorf("after a restart the key opened %s, want %s", third.ID, again.ID)
			}
			// The first one is saved again: its failure delivered, then paid late.
			evs := r.pending()
			if len(evs) != 1 {
				t.Errorf("%d events for the dead checkout, want its one failure", len(evs))
			}
			for _, ev := range evs {
				if ev.Payment.ID != co.PaymentID || ev.Type != payments.EventPaymentFailed {
					t.Errorf("pending: %+v", ev)
				}
				if err := r.p.Delivered(ev.ID); err != nil {
					t.Fatal(err)
				}
			}
			if ev := r.mustPay(co); ev.Payment.ID != co.PaymentID || ev.Type != payments.EventPaymentPaid {
				t.Errorf("paid late: %+v", ev)
			}
			if fourth := r.checkout(q); fourth.ID != again.ID {
				t.Errorf("saving the first gave the key back to it")
			}
			if pay, err := r.p.Payment(ctx, co.PaymentID); err != nil || pay.State != payments.PaymentPaid {
				t.Errorf("the first payment: %+v, %v", pay, err)
			}
		})
	}
}

// TestKeyOfAPaidCheckout: a key whose checkout was paid, or whose payment was
// notified and isn't verified yet, never opens another one to pay again.
func TestKeyOfAPaidCheckout(t *testing.T) {
	for _, fault := range []string{"", "500"} {
		for _, after := range []time.Duration{0, 2 * time.Hour} {
			r := newRig(t, "https://kit.example/hook")
			q := order("order-1", 4999)
			q.IdempotencyKey = "k-1"
			co := r.checkout(q)
			if fault != "" {
				r.s.fault("/transaction/verify", fault)
			}
			r.paid(co)
			r.c.add(after)
			// What P24 says now doesn't matter, nor whether it answers.
			r.s.fault("/transaction/by/sessionId", "down")
			if again := r.checkout(q); again.ID != co.ID {
				t.Errorf("verify %q, %s later: the key opened a second checkout", fault, after)
			}
		}
	}
	t.Run("failed before its time", func(t *testing.T) {
		r := newRig(t, "https://kit.example/hook")
		q := order("order-1", 4999)
		q.IdempotencyKey = "k-1"
		co := r.checkout(q)
		rec, _ := r.p.st.get(co.PaymentID)
		if _, err := r.p.fail(rec, "P24 returned the payment to the buyer"); err != nil {
			t.Fatal(err)
		}
		if again := r.checkout(q); again.ID == co.ID {
			t.Error("the key gave a failed checkout")
		}
	})
	t.Run("the notification never came", func(t *testing.T) {
		r := newRig(t, "https://kit.example/hook")
		q := order("order-1", 4999)
		q.IdempotencyKey = "k-1"
		co := r.checkout(q)
		r.s.pay(co.PaymentID, 154)
		r.c.add(31 * time.Minute)
		if again := r.checkout(q); again.ID != co.ID {
			t.Error("paid at P24, yet the key opened a second checkout")
		}
		if evs := r.pending(); len(evs) != 1 || evs[0].Type != payments.EventPaymentPaid {
			t.Errorf("the payment found by the lookup is not reported: %v", evs)
		}
	})
	t.Run("P24 doesn't answer", func(t *testing.T) {
		r := newRig(t, "https://kit.example/hook")
		q := order("order-1", 4999)
		q.IdempotencyKey = "k-1"
		r.checkout(q)
		r.c.add(31 * time.Minute)
		r.s.fault("/transaction/by/sessionId", "down")
		if again, err := r.p.CreateCheckout(context.Background(), q); err == nil {
			t.Errorf("not known whether the first was paid, yet %s was opened", again.ID)
		}
	})
}

// TestKeyForAnotherRequest: a key is for one mode, interval, amount and
// reference; while its checkout is open and after it died.
func TestKeyForAnotherRequest(t *testing.T) {
	for name, c := range map[string]struct {
		first, then payments.CheckoutRequest
	}{
		"one-off, then subscription": {order("o", 2900), subscription("o", 2900)},
		"subscription, then one-off": {subscription("o", 2900), order("o", 2900)},
		"month, then year": {subscription("o", 2900), func() payments.CheckoutRequest {
			q := subscription("o", 2900)
			q.Interval = payments.IntervalYear
			return q
		}()},
		"another amount":    {order("o", 2900), order("o", 2901)},
		"another reference": {order("o", 2900), order("p", 2900)},
	} {
		for _, after := range []time.Duration{0, 31 * time.Minute} {
			r := newRig(t, "https://kit.example/hook", "recurring", "card")
			c.first.IdempotencyKey, c.then.IdempotencyKey = "k-1", "k-1"
			r.checkout(c.first)
			r.c.add(after)
			if co, err := r.p.CreateCheckout(context.Background(), c.then); err == nil {
				t.Errorf("%s, %s later: the key gave %+v", name, after, co)
			}
		}
	}
}

// TestCancelSaysWhatItDid: a cancel that dropped the card is a cancelled
// subscription, again too; with nothing to cancel it is ErrNotFound.
func TestCancelSaysWhatItDid(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, "https://kit.example/hook", "recurring", "card")
	co := r.checkout(subscription("sub-1", 2900))
	r.mustPay(co)
	for range 2 {
		sub, err := r.p.CancelSubscription(ctx, co.SubscriptionID)
		if err != nil || sub.State != payments.SubscriptionCancelled || sub.ID != co.SubscriptionID || sub.Reference != "sub-1" ||
			sub.Interval != payments.IntervalMonth || sub.Price != (payments.Money{Amount: 2900, Currency: "PLN"}) {
			t.Errorf("cancel: %+v, %v", sub, err)
		}
		if rec, _ := r.p.st.get(co.PaymentID); rec.CardRef != "" || !rec.CardEnded {
			t.Errorf("the card after a cancel: %q, ended %v", rec.CardRef, rec.CardEnded)
		}
		r.restart()
	}
	one := r.checkout(order("order-1", 100))
	for _, id := range []string{"sub-unknown", "", one.PaymentID} {
		if sub, err := r.p.CancelSubscription(ctx, id); !errors.Is(err, payments.ErrNotFound) {
			t.Errorf("cancel of %q: %+v, %v", id, sub, err)
		}
	}
}
