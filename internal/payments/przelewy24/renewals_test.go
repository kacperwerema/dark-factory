package przelewy24

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

func TestRefunds(t *testing.T) {
	ctx := context.Background()
	paid := func(t *testing.T) (*kit, payments.Checkout) {
		k := newKit(t)
		co := k.open(order("order-1", 4999))
		x := k.s.pay(co.PaymentID, 154)
		k.post(k.s.note(x, 4999, 4999))
		return k, co
	}
	refund := func(k *kit, co payments.Checkout, amt int64, key string) (payments.Refund, error) {
		return k.p.Refund(ctx, payments.RefundRequest{PaymentID: co.PaymentID, Amount: amt, IdempotencyKey: key, Reason: "a reason that is longer than P24's thirty-five characters"})
	}
	t.Run("lost answer", func(t *testing.T) {
		k, co := paid(t)
		k.s.fault("/transaction/refund", "lost")
		if _, err := refund(k, co, 1000, "r-1"); err == nil {
			t.Fatal("a refund with an unknown outcome was reported as done")
		}
		k.reboot()
		a, err := refund(k, co, 1000, "r-1")
		b, err2 := refund(k, co, 1000, "r-1")
		if err != nil || err2 != nil || a != b {
			t.Errorf("the same key: %+v %v, %+v %v", a, err, b, err2)
		}
		if n := len(k.s.tx(co.PaymentID).refunds); n != 1 {
			t.Errorf("%d refunds at P24", n)
		}
		k.s.wg.Wait()
		k.tick()
		if got := k.app.types(); got != "payment.paid payment.refunded" {
			t.Errorf("the app got %q", got)
		}
	})
	t.Run("never reached P24", func(t *testing.T) {
		k, co := paid(t)
		k.s.fault("/transaction/refund", "down", "500")
		refund(k, co, 1000, "r-1")
		refund(k, co, 1000, "r-1")
		if _, err := refund(k, co, 4500, "r-2"); err == nil {
			t.Error("a refund that may be out doesn't count against what is left")
		}
		if _, err := refund(k, co, 1000, "r-1"); err != nil {
			t.Errorf("the retry under its key: %v", err)
		}
		if n := len(k.s.tx(co.PaymentID).refunds); n != 1 {
			t.Errorf("%d refunds at P24", n)
		}
	})
	t.Run("rejected later", func(t *testing.T) {
		k, co := paid(t)
		k.s.slowRefunds = true
		if _, err := refund(k, co, 4999, "r-1"); err != nil {
			t.Fatal(err)
		}
		if pay, _ := k.p.Payment(ctx, co.PaymentID); pay.State != payments.PaymentPaid || pay.Refunded != 0 {
			t.Errorf("a refund that waits: %s, %d", pay.State, pay.Refunded)
		}
		x := k.s.tx(co.PaymentID)
		k.s.mu.Lock()
		x.refunds[0]["status"] = 4
		body := k.s.refundNote(x, x.refunds[0]["requestId"].(string), 4999, 1)
		k.s.slowRefunds = false
		k.s.mu.Unlock()
		if code := k.post(body); code != 200 {
			t.Errorf("a rejected refund's notification: %d", code)
		}
		if rec, _ := k.p.st.get(co.PaymentID); rec.Refunds[0].State != refundRejected {
			t.Errorf("after the notification the refund is %s", rec.Refunds[0].State)
		}
		if got := k.app.types(); got != "payment.paid" {
			t.Errorf("a rejected refund: the app got %q", got)
		}
		if _, err := refund(k, co, 4999, "r-1"); err == nil {
			t.Error("the rejected key refunded")
		}
		if _, err := refund(k, co, 4999, "r-2"); err != nil {
			t.Errorf("a rejected refund still counts: %v", err)
		}
	})
	t.Run("notification lost", func(t *testing.T) {
		k, co := paid(t)
		k.s.muteRefunds = true
		refund(k, co, 0, "r-1")
		k.tick()
		k.tick()
		if got := k.app.types(); got != "payment.paid payment.refunded" {
			t.Errorf("the app got %q", got)
		}
		k.post(k.s.refundNote(k.s.tx(co.PaymentID), hexHash("refund", co.PaymentID, "r-1"), 4999, 0))
		if got := k.app.types(); got != "payment.paid payment.refunded" {
			t.Errorf("after a late notification: %q", got)
		}
	})
	t.Run("in the panel, and forged", func(t *testing.T) {
		k, co := paid(t)
		x := k.s.tx(co.PaymentID)
		body := k.s.refundNote(x, "", 500, 0)
		if code := k.post(bytes.Replace(body, []byte(`"amount":500`), []byte(`"amount":4999`), 1)); code != 400 {
			t.Errorf("a changed refund: %d", code)
		}
		k.post(body)
		k.post(body)
		if got := k.app.types(); got != "payment.paid payment.refunded" {
			t.Errorf("the app got %q", got)
		}
	})
}

// subscribed is a kit with a card subscription paid now.
func subscribed(t *testing.T) (*kit, payments.Checkout) {
	k := newKit(t, "recurring", "card")
	co := k.open(subscription("sub-1", 2900))
	x := k.s.pay(co.PaymentID, 218)
	if code := k.post(k.s.note(x, 2900, 2900)); code != 200 {
		t.Fatalf("first payment: %d", code)
	}
	return k, co
}

func (k *kit) sub(co payments.Checkout) payments.Subscription {
	k.t.Helper()
	s, err := k.svc.Renewals.Subscription(co.SubscriptionID)
	if err != nil {
		k.t.Fatal(err)
	}
	return s
}

// charges counts the tokens P24 was told to charge.
func (k *kit) charges() int {
	k.s.mu.Lock()
	defer k.s.mu.Unlock()
	n := 0
	for _, x := range k.s.txs {
		n += x.charges
	}
	return n
}

func TestCardRenewals(t *testing.T) {
	month := 31 * 24 * time.Hour
	t.Run("renewed", func(t *testing.T) {
		k, co := subscribed(t)
		if m := k.sub(co).Mandate; m == nil || m.ID != "card-"+co.PaymentID || m.ExpiresAt == nil || !m.ExpiresAt.Equal(time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("mandate %+v", m)
		}
		k.c.add(month)
		k.tick()
		k.tick()
		if got := k.app.types(); got != "payment.paid subscription.renewed" || k.charges() != 1 {
			t.Errorf("the app got %q, %d charge(s)", got, k.charges())
		}
		k.reboot()
		k.tick()
		if k.charges() != 1 {
			t.Errorf("%d charges after a restart", k.charges())
		}
	})
	t.Run("declined", func(t *testing.T) {
		k, co := subscribed(t)
		k.s.charge = "declined"
		k.c.add(month)
		k.tick()
		k.tick()
		if got := k.app.types(); got != "payment.paid subscription.past_due" || k.sub(co).State != payments.SubscriptionPastDue {
			t.Errorf("the app got %q, %s", got, k.sub(co).State)
		}
	})
	t.Run("answer lost", func(t *testing.T) {
		k, _ := subscribed(t)
		k.s.fault("/card/charge", "lost")
		k.c.add(month)
		k.tick()
		k.reboot()
		k.tick()
		if got := k.app.types(); got != "payment.paid subscription.renewed" || k.charges() != 1 {
			t.Errorf("the app got %q, %d charge(s)", got, k.charges())
		}
	})
	t.Run("registered, not sent", func(t *testing.T) {
		k, _ := subscribed(t)
		k.s.fault("/card/charge", "401")
		k.c.add(month)
		k.tick()
		if k.charges() != 0 {
			t.Fatalf("%d charges", k.charges())
		}
		k.reboot()
		k.tick()
		k.tick()
		if got := k.app.types(); got != "payment.paid subscription.renewed" || k.charges() != 1 || k.s.count("/transaction/register") != 2 {
			t.Errorf("the app got %q, %d charge(s), %d registered", got, k.charges(), k.s.count("/transaction/register"))
		}
	})
	t.Run("sent, never answered", func(t *testing.T) {
		k, co := subscribed(t)
		k.s.charge = "silent"
		k.s.fault("/card/charge", "500") // never reached: the adapter can't know
		k.c.add(month)
		k.tick()
		for range 3 {
			k.c.add(20 * time.Hour)
			k.tick()
		}
		if n := k.s.count("/card/charge"); n != 1 || k.sub(co).State != payments.SubscriptionActive {
			t.Errorf("an unknown charge: %d calls, %s", n, k.sub(co).State)
		}
		k.c.add(13 * time.Hour)
		k.tick()
		if got := k.app.types(); got != "payment.paid subscription.unresolved" || k.s.count("/card/charge") != 1 {
			t.Errorf("after 72 hours: %q, %d calls", got, k.s.count("/card/charge"))
		}
	})
	t.Run("no reusable card", func(t *testing.T) {
		k := newKit(t, "recurring", "card")
		k.s.noCard = true
		co := k.open(subscription("sub-1", 2900))
		x := k.s.pay(co.PaymentID, 218)
		k.post(k.s.note(x, 2900, 2900))
		k.c.add(month)
		k.tick()
		if got := k.app.types(); got != "payment.paid subscription.past_due" || k.charges() != 0 {
			t.Errorf("the app got %q, %d charge(s)", got, k.charges())
		}
	})
	t.Run("card info down at first", func(t *testing.T) {
		k := newKit(t, "recurring", "card")
		k.s.fault("/card/info", "down", "down")
		co := k.open(subscription("sub-1", 2900))
		x := k.s.pay(co.PaymentID, 218)
		k.post(k.s.note(x, 2900, 2900))
		k.c.add(month)
		k.tick()
		if k.charges() != 0 || k.sub(co).State != payments.SubscriptionActive {
			t.Errorf("card info down: %d charge(s), %s", k.charges(), k.sub(co).State)
		}
		k.tick()
		k.tick()
		if got := k.app.types(); got != "payment.paid subscription.renewed" {
			t.Errorf("the app got %q", got)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		k, co := subscribed(t)
		if _, err := cancelVia(k, co); err != nil {
			t.Fatal(err)
		}
		rec, _ := k.p.st.get(co.PaymentID)
		if rec.CardRef != "" {
			t.Error("the card reference is kept after a cancel")
		}
		k.c.add(month)
		k.tick()
		if k.charges() != 0 {
			t.Errorf("%d charge(s) after the cancel", k.charges())
		}
	})
}

// cancelVia cancels through the kit's API.
func cancelVia(k *kit, co payments.Checkout) (int, error) {
	req, _ := http.NewRequest("POST", k.srv.URL+"/v1/subscriptions/"+co.SubscriptionID+"/cancel", nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return resp.StatusCode, fmt.Errorf("cancel: %d", resp.StatusCode)
	}
	return 200, nil
}
